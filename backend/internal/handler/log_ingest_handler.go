package handler

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// LogIngestHandler accepts trusted multipart log-file uploads.
type LogIngestHandler struct {
	service        *service.LogIngestService
	maxUploadBytes int64
}

func NewLogIngestHandler(logService *service.LogIngestService, cfg *config.Config) *LogIngestHandler {
	handler := &LogIngestHandler{service: logService}
	if cfg != nil {
		handler.maxUploadBytes = cfg.LogIngest.MaxUploadBytes
	}
	return handler
}

// Ingest appends exactly one uploaded file without adding any bytes around its content.
func (h *LogIngestHandler) Ingest(c *gin.Context) {
	if h == nil || h.service == nil || h.maxUploadBytes <= 0 {
		response.Error(c, http.StatusServiceUnavailable, "LOG_INGEST_UNAVAILABLE")
		return
	}
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") {
		response.Error(c, http.StatusUnsupportedMediaType, "UNSUPPORTED_CONTENT_TYPE")
		return
	}
	reader, err := c.Request.MultipartReader()
	if err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_MULTIPART")
		return
	}

	var upload *service.StagedLogUpload
	defer func() {
		if upload != nil {
			_ = upload.Cleanup()
		}
	}()

	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			if isRequestTooLarge(nextErr) {
				response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE")
				return
			}
			response.Error(c, http.StatusBadRequest, "INVALID_MULTIPART")
			return
		}
		if part.FormName() != "file" || upload != nil {
			_ = part.Close()
			response.Error(c, http.StatusBadRequest, "INVALID_MULTIPART")
			return
		}
		upload, err = h.service.StageUpload(c.Request.Context(), part)
		_ = part.Close()
		if err != nil {
			if errors.Is(err, service.ErrLogIngestTooLarge) {
				response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE")
				return
			}
			response.Error(c, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE")
			return
		}
	}
	if upload == nil {
		response.Error(c, http.StatusBadRequest, "MISSING_FILE")
		return
	}

	if _, err := h.service.CommitUpload(c.Request.Context(), upload); err != nil {
		if errors.Is(err, service.ErrLogIngestInsufficientStorage) {
			response.Error(c, http.StatusInsufficientStorage, "INSUFFICIENT_STORAGE")
			return
		}
		response.Error(c, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE")
		return
	}
	response.Success(c, nil)
}

func isRequestTooLarge(err error) bool {
	var maxBytesErr *http.MaxBytesError
	return errors.As(err, &maxBytesErr)
}
