package enterprise

import (
	"slices"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"gorm.io/gorm"
)

const costFactMembershipBeforeKey = "enterprise:cost_fact_membership_before"

// The hooks also cover bulk Updates and external-directory synchronization.
// The invalidation intent commits with the membership mutation, so readers
// cannot observe the new membership together with still-current old facts.
func (membership *UserDepartment) BeforeUpdate(tx *gorm.DB) error {
	return captureCostFactMemberships(tx, membership.Id)
}

func (membership *UserDepartment) BeforeDelete(tx *gorm.DB) error {
	return captureCostFactMemberships(tx, membership.Id)
}

func captureCostFactMemberships(tx *gorm.DB, id int) error {
	if !tx.Migrator().HasTable(&CostFactDataset{}) {
		return nil
	}
	query := tx.Session(&gorm.Session{NewDB: true}).Model(&UserDepartment{})
	if where, exists := tx.Statement.Clauses["WHERE"]; exists && where.Expression != nil {
		query = query.Where(where.Expression)
	} else if id == 0 {
		return nil
	}
	if id > 0 {
		query = query.Where("id = ?", id)
	}
	var before []UserDepartment
	if err := query.Find(&before).Error; err != nil {
		return err
	}
	tx.Statement.Settings.Store(costFactMembershipBeforeKey, before)
	return nil
}

func (membership *UserDepartment) AfterCreate(tx *gorm.DB) error {
	return invalidateCostFactMembershipChange(tx, UserDepartment{}, *membership)
}

func (membership *UserDepartment) AfterUpdate(tx *gorm.DB) error {
	stored, exists := tx.Statement.Settings.Load(costFactMembershipBeforeKey)
	if !exists {
		return nil
	}
	before := stored.([]UserDepartment)
	for start := 0; start < len(before); start += 500 {
		batch := before[start:min(start+500, len(before))]
		ids := make([]int, 0, len(batch))
		for _, old := range batch {
			ids = append(ids, old.Id)
		}
		var updated []UserDepartment
		if err := tx.Session(&gorm.Session{NewDB: true}).Where("id IN ?", ids).Find(&updated).Error; err != nil {
			return err
		}
		byID := make(map[int]UserDepartment, len(updated))
		for _, current := range updated {
			byID[current.Id] = current
		}
		for _, old := range batch {
			if err := invalidateCostFactMembershipChange(tx, old, byID[old.Id]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (membership *UserDepartment) AfterDelete(tx *gorm.DB) error {
	stored, exists := tx.Statement.Settings.Load(costFactMembershipBeforeKey)
	if !exists {
		return nil
	}
	for _, old := range stored.([]UserDepartment) {
		if err := invalidateCostFactMembershipChange(tx, old, UserDepartment{}); err != nil {
			return err
		}
	}
	return nil
}

func invalidateCostFactMembershipChange(tx *gorm.DB, before, after UserDepartment) error {
	now := time.Now().Unix()
	closed := now - now%3600
	var boundaries []int64
	var ranges [2][2]int64
	for i, membership := range []UserDepartment{before, after} {
		if membership.Id == 0 || membership.Status == constant.EnterpriseMembershipStatusPending {
			continue
		}
		from, to := max(int64(0), membership.JoinedAt), closed
		if membership.LeftAt > 0 && membership.LeftAt < closed {
			to = membership.LeftAt + 1
		}
		if from >= to {
			continue
		}
		ranges[i] = [2]int64{from, to}
		boundaries = append(boundaries, from, to)
	}
	slices.Sort(boundaries)
	boundaries = slices.Compact(boundaries)
	sameIdentity := before.UserId == after.UserId && before.DepartmentId == after.DepartmentId && before.TenantId == after.TenantId
	for i := 0; i+1 < len(boundaries); i++ {
		from, to := boundaries[i], boundaries[i+1]
		wasEffective := from >= ranges[0][0] && from < ranges[0][1]
		isEffective := from >= ranges[1][0] && from < ranges[1][1]
		if sameIdentity && wasEffective == isEffective || !wasEffective && !isEffective {
			continue
		}
		userID := after.UserId
		if userID == 0 {
			userID = before.UserId
		}
		if err := InvalidateCostFactRange(tx, from, to, "membership_change", userID); err != nil {
			return err
		}
	}
	return nil
}
