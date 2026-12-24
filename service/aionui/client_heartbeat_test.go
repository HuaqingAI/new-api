package aionui

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	dtoaionui "github.com/QuantumNous/new-api/dto/aionui"
	"github.com/QuantumNous/new-api/model"
	aionuimodel "github.com/QuantumNous/new-api/model/aionui"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestClientHeartbeatReportUpsertsAuthoritativeInstallation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &entmodel.Department{}, &entmodel.UserDepartment{}))
	require.NoError(t, aionuimodel.Migrate(db))
	require.NoError(t, aionuimodel.Migrate(db))
	require.NoError(t, db.Create(&model.User{
		Id:          7,
		Username:    "alice",
		DisplayName: "Alice Authoritative",
		Email:       "Alice@Example.com",
		Status:      common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&entmodel.Department{
		Id:     3,
		Name:   "Engineering",
		Status: constant.DepartmentStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		UserId:       7,
		DepartmentId: 3,
		Status:       constant.EnterpriseMembershipStatusActive,
	}).Error)

	service := NewClientHeartbeatService(db)
	firstReportedAt := time.Date(2026, 9, 11, 1, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return firstReportedAt }
	response, err := service.Report(testClientHeartbeatInput("device-1", "192.168.1.10"))
	require.NoError(t, err)
	assert.Equal(t, firstReportedAt.Format(time.RFC3339), response.AcceptedAt)
	assert.Equal(t, 1800, response.NextHeartbeatSeconds)

	secondReportedAt := firstReportedAt.Add(30 * time.Minute)
	service.now = func() time.Time { return secondReportedAt }
	_, err = service.Report(testClientHeartbeatInput("device-1", "10.0.0.8"))
	require.NoError(t, err)
	_, err = service.Report(testClientHeartbeatInput("device-2", "172.16.1.8"))
	require.NoError(t, err)

	var installation aionuimodel.ClientInstallation
	require.NoError(t, db.Where("device_id = ?", "device-1").First(&installation).Error)
	assert.Equal(t, "alice@example.com", installation.Email)
	assert.Equal(t, "Alice Authoritative", installation.DisplayName)
	assert.Equal(t, "[\"Engineering\"]", installation.DepartmentNamesJSON)
	assert.Equal(t, "10.0.0.8", installation.LanIP)
	assert.Equal(t, firstReportedAt, installation.FirstHeartbeatAt)
	assert.Equal(t, secondReportedAt, installation.LastHeartbeatAt)

	listed, err := service.List(ClientInstallationQuery{})
	require.NoError(t, err)
	assert.Equal(t, 2, listed.Total)
	assert.Equal(t, 1, listed.Summary.TotalUsers)
	assert.Equal(t, 2, listed.Summary.TotalInstallations)
	assert.Equal(t, 1, listed.Summary.ActiveUsers)
	assert.Equal(t, 2, listed.Summary.ActiveInstallations)
}

func TestClientHeartbeatRejectsNonRFC1918IPv4(t *testing.T) {
	testCases := []string{
		"8.8.8.8",
		"127.0.0.1",
		"169.254.1.1",
		"192.168.1.2,10.0.0.1",
		"fd00::1",
	}
	for _, lanIP := range testCases {
		t.Run(lanIP, func(t *testing.T) {
			_, err := validateClientHeartbeatInput(testClientHeartbeatInput("device-1", lanIP))
			require.ErrorIs(t, err, ErrClientHeartbeatInvalidInput)
		})
	}
}

func testClientHeartbeatStatistics(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&model.User{}, &entmodel.Department{}, &entmodel.UserDepartment{}))
	require.NoError(t, aionuimodel.Migrate(db))
	require.NoError(t, db.Create(&[]model.User{
		{Id: 7, Username: "alice", Email: "alice@example.com", AffCode: "alice", Status: common.UserStatusEnabled},
		{Id: 8, Username: "bob", Email: "bob@example.com", AffCode: "bob", Status: common.UserStatusEnabled},
		{Id: 9, Username: "carol", Email: "carol@example.com", AffCode: "carol", Status: common.UserStatusEnabled},
	}).Error)
	service := NewClientHeartbeatService(db)
	now := time.Date(2026, 9, 10, 15, 59, 59, 0, time.UTC)
	service.now = func() time.Time { return now }
	_, err := service.Report(testClientHeartbeatInput("device-1", "192.168.1.10"))
	require.NoError(t, err)
	_, err = service.Report(testClientHeartbeatInput("device-2", "192.168.1.11"))
	require.NoError(t, err)
	carolInput := testClientHeartbeatInput("device-4", "192.168.1.13")
	carolInput.UserId = 9
	_, err = service.Report(carolInput)
	require.NoError(t, err)

	now = now.Add(time.Second) // Midnight in Beijing, still September 10 in UTC.
	_, err = service.Report(testClientHeartbeatInput("device-1", "192.168.1.10"))
	require.NoError(t, err)
	bobInput := testClientHeartbeatInput("device-3", "192.168.1.12")
	bobInput.UserId = 8
	_, err = service.Report(bobInput)
	require.NoError(t, err)
	_, err = service.Report(bobInput)
	require.NoError(t, err)

	listed, err := service.List(ClientInstallationQuery{})
	require.NoError(t, err)
	assert.Equal(t, 2, listed.Summary.TodayActiveUsers)
	assert.Equal(t, 3, listed.Summary.ActiveUsers)
	assert.Equal(t, 3, listed.Summary.TotalUsers)
	assert.Equal(t, 4, listed.Total)
	for _, item := range listed.Items {
		assert.Equal(t, "enabled", item.UserStatus)
	}

	now = now.Add(24*time.Hour - time.Second)
	listed, err = service.List(ClientInstallationQuery{})
	require.NoError(t, err)
	assert.Equal(t, 2, listed.Summary.TodayActiveUsers)
	assert.Zero(t, listed.Summary.ActiveUsers)

	now = now.Add(time.Second)
	bobInput.DeviceId = "device-1" // A different account takes over the same installation.
	_, err = service.Report(bobInput)
	require.NoError(t, err)
	listed, err = service.List(ClientInstallationQuery{})
	require.NoError(t, err)
	assert.Equal(t, 1, listed.Summary.TodayActiveUsers)
	assert.Equal(t, 1, listed.Summary.ActiveUsers)

	filtered, err := service.List(ClientInstallationQuery{Keyword: "alice", Platform: "mac_x64", Version: "9.9.9"})
	require.NoError(t, err)
	assert.Empty(t, filtered.Items)
	assert.Equal(t, listed.Summary, filtered.Summary)

	// Status -1 marks deactivation even without a soft-delete timestamp.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 9).Update("status", -1).Error)
	listed, err = service.List(ClientInstallationQuery{Keyword: "carol"})
	require.NoError(t, err)
	require.Len(t, listed.Items, 1)
	assert.Equal(t, "deleted", listed.Items[0].UserStatus)

	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 7).Update("status", common.UserStatusDisabled).Error)
	listed, err = service.List(ClientInstallationQuery{Keyword: "alice"})
	require.NoError(t, err)
	require.Len(t, listed.Items, 1)
	assert.Equal(t, "disabled", listed.Items[0].UserStatus)
	require.NoError(t, db.Delete(&model.User{}, 7).Error)
	listed, err = service.List(ClientInstallationQuery{Keyword: "alice"})
	require.NoError(t, err)
	require.Len(t, listed.Items, 1)
	assert.Equal(t, "deleted", listed.Items[0].UserStatus)
	require.NoError(t, db.Unscoped().Delete(&model.User{}, 8).Error)
	listed, err = service.List(ClientInstallationQuery{Keyword: "bob"})
	require.NoError(t, err)
	require.Len(t, listed.Items, 2)
	for _, item := range listed.Items {
		assert.Equal(t, "deleted", item.UserStatus)
	}
}

func TestClientHeartbeatDatabaseMigrationMatrix(t *testing.T) {
	testCases := []struct {
		name string
		dsn  string
		open func(string) gorm.Dialector
	}{
		{name: "sqlite", dsn: ":memory:", open: sqlite.Open},
		{name: "mysql", dsn: os.Getenv("AIONUI_HEARTBEAT_TEST_MYSQL_DSN"), open: mysql.Open},
		{name: "postgres", dsn: os.Getenv("AIONUI_HEARTBEAT_TEST_POSTGRES_DSN"), open: postgres.Open},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			if strings.TrimSpace(testCase.dsn) == "" {
				t.Skip("AIONUI_HEARTBEAT_TEST_" + strings.ToUpper(testCase.name) + "_DSN is not configured")
			}
			db, err := gorm.Open(testCase.open(testCase.dsn), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			// The opt-in DSNs must point at isolated test databases.
			require.NoError(t, db.Migrator().DropTable(&aionuimodel.ClientInstallation{}, &entmodel.UserDepartment{}, &entmodel.Department{}, &model.User{}))
			testClientHeartbeatStatistics(t, db)
			var before, after []aionuimodel.ClientInstallation
			require.NoError(t, db.Order("id").Find(&before).Error)
			require.NoError(t, aionuimodel.Migrate(db))
			require.NoError(t, aionuimodel.Migrate(db))
			require.NoError(t, db.Order("id").Find(&after).Error)
			assert.Equal(t, before, after)
			assert.True(t, db.Migrator().HasIndex(&aionuimodel.ClientInstallation{}, "uq_aionui_client_installations_device"))
		})
	}
}

func testClientHeartbeatInput(deviceID string, lanIP string) ClientHeartbeatInput {
	return ClientHeartbeatInput{
		UserId:        7,
		DeviceId:      deviceID,
		ClientVersion: "1.2.3",
		Platform:      "windows_x64",
		LanIP:         lanIP,
		User: dtoaionui.ClientHeartbeatUserInfo{
			Email:       "spoofed@example.com",
			Name:        "Spoofed User",
			Departments: []string{"Spoofed Department"},
		},
	}
}
