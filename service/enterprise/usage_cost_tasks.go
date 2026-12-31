package enterprise

import (
	"cmp"
	"slices"

	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type usageCostTaskLog struct {
	UserID    int
	ChannelID int
	CreatedAt int64
	TaskID    string
}

type usageCostTaskCharge struct {
	TaskID    string
	UserID    int
	ChannelID int
	CreatedAt int64
	Quota     int
}

type usageCostTaskKey struct {
	TaskID    string
	UserID    int
	ChannelID int
}

type usageCostTaskState struct {
	ID         int64
	TaskID     string
	UserID     int
	ChannelID  int
	Status     model.TaskStatus
	Quota      int
	FinishTime int64
}

// resolveUsageCostTaskCharges replaces a task's submission reservation with its
// completed quota, once, on the original consumption date. The caller still
// uses every original consume row when checking the usage source snapshots.
// settledBefore is the current aggregation watermark, independently of the
// report's date range, so a later completion can correct a historical period.
// Missing or ambiguous tasks and unconfirmed final costs are intentionally
// excluded without marking otherwise supported costs as incomplete.
func resolveUsageCostTaskCharges(db *gorm.DB, taskLogs []usageCostTaskLog, settledBefore int64) ([]usageCostTaskCharge, error) {
	charges := make([]usageCostTaskCharge, 0)
	initialByTask := make(map[usageCostTaskKey]usageCostTaskLog)
	taskIDs := make(map[string]struct{})
	for _, row := range taskLogs {
		if row.TaskID == "" {
			continue
		}
		key := usageCostTaskKey{TaskID: row.TaskID, UserID: row.UserID, ChannelID: row.ChannelID}
		initial, exists := initialByTask[key]
		if !exists || row.CreatedAt < initial.CreatedAt {
			initialByTask[key] = row
		}
		taskIDs[row.TaskID] = struct{}{}
	}

	ids := make([]string, 0, len(taskIDs))
	for id := range taskIDs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	tasksByKey := make(map[usageCostTaskKey]usageCostTaskState, len(initialByTask))
	ambiguous := make(map[usageCostTaskKey]bool)
	// Keep each IN list below SQLite's conservative parameter limit and avoid
	// one database read per task. No persisted task payload or credentials load.
	const batchSize = 500
	for start := 0; start < len(ids); start += batchSize {
		var tasks []usageCostTaskState
		if err := db.Model(&model.Task{}).Select("id", "task_id", "user_id", "channel_id", "status", "quota", "finish_time").
			Where("task_id IN ?", ids[start:min(start+batchSize, len(ids))]).Find(&tasks).Error; err != nil {
			return nil, err
		}
		for _, task := range tasks {
			key := usageCostTaskKey{TaskID: task.TaskID, UserID: task.UserID, ChannelID: task.ChannelID}
			if _, requested := initialByTask[key]; !requested {
				continue
			}
			if previous, exists := tasksByKey[key]; exists {
				if previous.ID == task.ID {
					continue
				}
				ambiguous[key] = true
			}
			tasksByKey[key] = task
		}
	}
	for key, row := range initialByTask {
		task, exists := tasksByKey[key]
		if !exists || ambiguous[key] {
			continue
		}
		if task.Status != model.TaskStatusSuccess || task.FinishTime <= 0 || task.FinishTime >= settledBefore || task.Quota <= 0 {
			continue
		}
		charges = append(charges, usageCostTaskCharge{
			TaskID: row.TaskID,
			UserID: row.UserID, ChannelID: row.ChannelID,
			CreatedAt: row.CreatedAt, Quota: task.Quota,
		})
	}
	slices.SortFunc(charges, func(a, b usageCostTaskCharge) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.UserID, b.UserID), cmp.Compare(a.ChannelID, b.ChannelID))
	})
	return charges, nil
}
