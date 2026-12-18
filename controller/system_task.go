package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	enterpriseService "github.com/QuantumNous/new-api/service/enterprise"

	"github.com/gin-gonic/gin"
)

func GetCostFactSummary(c *gin.Context) {
	query, ok := bindCostFactManagementQuery(c)
	if !ok {
		return
	}
	result, err := enterpriseService.NewUsageAggregationService(model.DB).GetCostFactSummary(c.Request.Context(), query.DatasetID)
	if err != nil {
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	common.ApiSuccess(c, result)
}

func ListCostFactPlans(c *gin.Context) {
	query, ok := bindCostFactManagementQuery(c)
	if !ok {
		return
	}
	result, err := enterpriseService.NewUsageAggregationService(model.DB).ListCostFactPlans(c.Request.Context(), query)
	if err != nil {
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	common.ApiSuccess(c, result)
}

func ListCostFactWindows(c *gin.Context) {
	query, ok := bindCostFactManagementQuery(c)
	if !ok {
		return
	}
	result, err := enterpriseService.NewUsageAggregationService(model.DB).ListCostFactWindows(c.Request.Context(), query)
	if errors.Is(err, enterpriseService.ErrCostFactControlInvalid) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if err != nil {
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	common.ApiSuccess(c, result)
}

func RequestCostFactOperation(c *gin.Context) {
	var input enterpriseService.CostFactControlRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	result, err := enterpriseService.NewUsageAggregationService(model.DB).RequestCostFactOperation(c.Request.Context(), input, c.GetInt("id"))
	switch {
	case errors.Is(err, enterpriseService.ErrCostFactControlInvalid):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	case errors.Is(err, enterpriseService.ErrCostFactControlConflict):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Conflict"), gin.H{"code": "COST_FACT_REQUEST_CONFLICT"})
		return
	case err != nil:
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	// The durable request is already committed. The periodic scheduler also
	// discovers it if this best-effort immediate wake-up cannot be enqueued.
	_, _, _ = service.EnqueueSystemTask(model.SystemTaskTypeEnterpriseCostFacts, nil)
	c.JSON(http.StatusAccepted, gin.H{"success": true, "message": "", "data": result})
}

func bindCostFactManagementQuery(c *gin.Context) (enterpriseService.CostFactListQuery, bool) {
	var input struct {
		DatasetID string `form:"dataset_id"`
		Cursor    string `form:"cursor"`
		From      int64  `form:"from"`
		To        int64  `form:"to"`
		State     string `form:"state"`
		Limit     int    `form:"limit"`
	}
	var query enterpriseService.CostFactListQuery
	if err := c.ShouldBindQuery(&input); err != nil || input.Limit < 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return query, false
	}
	query.From, query.To, query.State, query.Limit = input.From, input.To, input.State, input.Limit
	if input.DatasetID != "" {
		id, err := strconv.ParseInt(input.DatasetID, 10, 64)
		if err != nil || id <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return query, false
		}
		query.DatasetID = id
	}
	if input.Cursor != "" {
		cursor, err := strconv.ParseInt(input.Cursor, 10, 64)
		if err != nil || cursor <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return query, false
		}
		query.Cursor = cursor
	}
	return query, true
}

func CreateLogCleanupSystemTask(c *gin.Context) {
	targetTimestamp, _ := strconv.ParseInt(c.Query("target_timestamp"), 10, 64)
	if targetTimestamp == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "target timestamp is required",
		})
		return
	}

	task, err := service.StartLogCleanupTask(targetTimestamp)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    task.ToResponse(),
	})
}

func GetCurrentSystemTask(c *gin.Context) {
	taskType := c.Query("type")
	if taskType == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "type is required",
		})
		return
	}

	task, err := model.GetActiveSystemTask(taskType)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if task == nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data":    nil,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    task.ToResponse(),
	})
}

func ListSystemTasks(c *gin.Context) {
	var query struct {
		model.SystemTaskFilter
		Offset int `form:"offset" binding:"gte=0"`
		Limit  int `form:"limit"`
	}
	if err := c.ShouldBindQuery(&query); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid system task filters"})
		return
	}

	tasks, total, err := model.ListSystemTasks(query.SystemTaskFilter, query.Offset, query.Limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	responses := make([]model.SystemTaskResponse, 0, len(tasks))
	for _, task := range tasks {
		responses = append(responses, task.ToResponse())
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    responses,
		"total":   total,
	})
}

func DeleteSystemTaskHistory(c *gin.Context) {
	var filter model.SystemTaskFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid system task filters"})
		return
	}
	deleted, err := model.DeleteSystemTaskHistory(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    gin.H{"deleted_count": deleted},
	})
}

func GetSystemTask(c *gin.Context) {
	taskID := c.Param("task_id")
	if taskID == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "task id is required",
		})
		return
	}

	task, err := model.GetSystemTaskByTaskID(taskID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if task == nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "task not found",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    task.ToResponse(),
	})
}
