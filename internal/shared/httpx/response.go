package httpx

import "github.com/gin-gonic/gin"

// PageMeta describes pagination metadata for list responses.
type PageMeta struct {
	Page       int    `json:"page,omitempty"`
	PageSize   int    `json:"page_size" validate:"required"`
	TotalItems *int64 `json:"total_items,omitempty"`
	TotalPages *int   `json:"total_pages,omitempty"`
	NextCursor string `json:"next_cursor,omitempty"`
}

// FieldError describes a validation error on a specific request field or query parameter.
type FieldError struct {
	Field   string `json:"field" example:"email" validate:"required"`
	Message string `json:"message" example:"email is required" validate:"required"`
}

// ErrorResponse represents a standard error response envelope.
type ErrorResponse struct {
	Success bool      `json:"success" example:"false" validate:"required"`
	Error   ErrorInfo `json:"error" validate:"required"`
}

// HealthResponse represents a standard health check response envelope.
type HealthResponse struct {
	Success bool       `json:"success" example:"true" validate:"required"`
	Data    HealthData `json:"data" validate:"required"`
}

// ErrorInfo represents structured error details in an error envelope.
type ErrorInfo struct {
	Code      string            `json:"code" example:"VALIDATION_ERROR" validate:"required"`
	Message   string            `json:"message" example:"Request validation failed" validate:"required"`
	RequestID string            `json:"request_id" example:"req_12345678-abcd" validate:"required"`
	Checks    map[string]string `json:"checks,omitempty"`
	Details   []FieldError      `json:"details,omitempty"`
}

// HealthData represents the status response payload of a health check.
type HealthData struct {
	Status string            `json:"status" example:"live" validate:"required"`
	Checks map[string]string `json:"checks,omitempty"`
}

// JSONSuccess writes a standard JSON success envelope.
func JSONSuccess(c *gin.Context, status int, data any) {
	c.JSON(status, gin.H{
		"success": true,
		"data":    data,
	})
}

// JSONPaginated writes a standard JSON success envelope with pagination metadata.
func JSONPaginated(c *gin.Context, status int, data any, meta PageMeta) {
	c.JSON(status, gin.H{
		"success": true,
		"data":    data,
		"meta":    meta,
	})
}

// MessageResponse acknowledges an action that has no resource to return.
type MessageResponse struct {
	Success bool        `json:"success" validate:"required" example:"true"`
	Data    MessageData `json:"data" validate:"required"`
}
type MessageData struct {
	Message string `json:"message" validate:"required" example:"Request accepted"`
}

func JSONMessage(c *gin.Context, status int, message string) {
	JSONSuccess(c, status, MessageData{Message: message})
}

func JSONError(c *gin.Context, status int, code, message string, details ...FieldError) {
	JSONErrorInfo(c, status, ErrorInfo{Code: code, Message: message, Details: details})
}

func JSONErrorInfo(c *gin.Context, status int, info ErrorInfo) {
	info.RequestID = c.GetString("request_id")
	c.JSON(status, ErrorResponse{Success: false, Error: info})
}
