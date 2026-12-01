package handler

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const logIngestTestToken = "log_ingest_0123456789abcdef0123456789abcdef"

func newLogIngestTestRouter(t *testing.T, maxUpload int64) (*gin.Engine, config.LogIngestConfig) {
	t.Helper()
	cfg := config.LogIngestConfig{
		Enabled:        true,
		AccessToken:    logIngestTestToken,
		Dir:            t.TempDir(),
		ActiveFile:     "info.log",
		BackupFile:     "info.log.1",
		MaxFileBytes:   1024,
		MaxUploadBytes: maxUpload,
	}
	fullCfg := &config.Config{LogIngest: cfg}
	handler := NewLogIngestHandler(service.NewLogIngestService(fullCfg), fullCfg)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1/integrations/log-files")
	group.Use(middleware.LogIngestAuth(cfg), middleware.RequestBodyLimit(cfg.RequestBodyLimitBytes()))
	group.POST("/ingest", handler.Ingest)
	return router, cfg
}

func multipartLogRequest(t *testing.T, path, token string, files ...[]byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for index, content := range files {
		part, err := writer.CreateFormFile("file", "error-"+string(rune('a'+index))+".log")
		require.NoError(t, err)
		_, err = part.Write(content)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	request := httptest.NewRequest(http.MethodPost, path, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return request
}

func serveLogRequest(router http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestLogIngestHandlerAppendsRawFile(t *testing.T) {
	router, cfg := newLogIngestTestRouter(t, 1024)
	payload := []byte("第一行\n{\"level\":\"error\"}\nstack line\nno trailing newline")

	response := serveLogRequest(router, multipartLogRequest(t, "/api/v1/integrations/log-files/ingest", logIngestTestToken, payload))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.JSONEq(t, `{"code":0,"message":"success"}`, response.Body.String())

	got, err := os.ReadFile(filepath.Join(cfg.Dir, cfg.ActiveFile))
	require.NoError(t, err)
	require.Equal(t, payload, got)
	staged, err := filepath.Glob(filepath.Join(cfg.Dir, ".log-ingest-*"))
	require.NoError(t, err)
	require.Empty(t, staged)
}

func TestLogIngestHandlerEmptyFileDoesNotChangeActiveLog(t *testing.T) {
	router, cfg := newLogIngestTestRouter(t, 1024)
	activePath := filepath.Join(cfg.Dir, cfg.ActiveFile)
	require.NoError(t, os.MkdirAll(cfg.Dir, 0o750))
	require.NoError(t, os.WriteFile(activePath, []byte("prefix"), 0o640))

	response := serveLogRequest(router, multipartLogRequest(t, "/api/v1/integrations/log-files/ingest", logIngestTestToken, nil))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	got, err := os.ReadFile(activePath)
	require.NoError(t, err)
	require.Equal(t, []byte("prefix"), got)
}

func TestLogIngestHandlerRejectsInvalidRequestsWithoutAppending(t *testing.T) {
	router, cfg := newLogIngestTestRouter(t, 4)
	path := "/api/v1/integrations/log-files/ingest"

	tests := []struct {
		name     string
		request  *http.Request
		expected int
	}{
		{name: "missing token", request: multipartLogRequest(t, path, "", []byte("ok")), expected: http.StatusUnauthorized},
		{name: "wrong token", request: multipartLogRequest(t, path, "wrong", []byte("ok")), expected: http.StatusUnauthorized},
		{name: "too large", request: multipartLogRequest(t, path, logIngestTestToken, []byte("12345")), expected: http.StatusRequestEntityTooLarge},
		{name: "multiple files", request: multipartLogRequest(t, path, logIngestTestToken, []byte("1"), []byte("2")), expected: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := serveLogRequest(router, test.request)
			require.Equal(t, test.expected, response.Code, response.Body.String())
			_, err := os.Stat(filepath.Join(cfg.Dir, cfg.ActiveFile))
			require.True(t, os.IsNotExist(err), "active log must not be created")
		})
	}

	var missing bytes.Buffer
	writer := multipart.NewWriter(&missing)
	require.NoError(t, writer.WriteField("note", "ignored"))
	require.NoError(t, writer.Close())
	missingRequest := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(missing.Bytes()))
	missingRequest.Header.Set("Content-Type", writer.FormDataContentType())
	missingRequest.Header.Set("Authorization", "Bearer "+logIngestTestToken)
	require.Equal(t, http.StatusBadRequest, serveLogRequest(router, missingRequest).Code)

	plainRequest := httptest.NewRequest(http.MethodPost, path, strings.NewReader("plain"))
	plainRequest.Header.Set("Content-Type", "text/plain")
	plainRequest.Header.Set("Authorization", "Bearer "+logIngestTestToken)
	require.Equal(t, http.StatusUnsupportedMediaType, serveLogRequest(router, plainRequest).Code)
}

func TestLogIngestHandlerDisabledReturnsNotFound(t *testing.T) {
	_, cfg := newLogIngestTestRouter(t, 1024)
	cfg.Enabled = false
	gin.SetMode(gin.TestMode)
	disabled := gin.New()
	disabled.POST("/ingest", middleware.LogIngestAuth(cfg), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	response := serveLogRequest(disabled, multipartLogRequest(t, "/ingest", logIngestTestToken, []byte("ignored")))
	require.Equal(t, http.StatusNotFound, response.Code)
}

func TestLogIngestHandlerInterruptedBodyDoesNotAppend(t *testing.T) {
	router, cfg := newLogIngestTestRouter(t, 1024)
	activePath := filepath.Join(cfg.Dir, cfg.ActiveFile)
	require.NoError(t, os.MkdirAll(cfg.Dir, 0o750))
	require.NoError(t, os.WriteFile(activePath, []byte("prefix"), 0o640))

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "error.log")
	require.NoError(t, err)
	_, err = io.WriteString(part, "partial")
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/integrations/log-files/ingest", io.MultiReader(bytes.NewReader(body.Bytes()), errorHTTPReader{}))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+logIngestTestToken)
	response := serveLogRequest(router, request)
	require.Contains(t, []int{http.StatusBadRequest, http.StatusServiceUnavailable}, response.Code)

	got, readErr := os.ReadFile(activePath)
	require.NoError(t, readErr)
	require.Equal(t, []byte("prefix"), got)
}

func TestLogIngestHandlerReturnsInsufficientStorage(t *testing.T) {
	cfg := config.LogIngestConfig{
		Enabled:        true,
		AccessToken:    logIngestTestToken,
		Dir:            t.TempDir(),
		ActiveFile:     "info.log",
		BackupFile:     "info.log.1",
		MaxFileBytes:   1024,
		MaxUploadBytes: 1024,
		MinFreeBytes:   1 << 62,
	}
	fullCfg := &config.Config{LogIngest: cfg}
	logHandler := NewLogIngestHandler(service.NewLogIngestService(fullCfg), fullCfg)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1/integrations/log-files")
	group.Use(middleware.LogIngestAuth(cfg), middleware.RequestBodyLimit(cfg.RequestBodyLimitBytes()))
	group.POST("/ingest", logHandler.Ingest)

	response := serveLogRequest(router, multipartLogRequest(t, "/api/v1/integrations/log-files/ingest", logIngestTestToken, []byte("content")))
	require.Equal(t, http.StatusInsufficientStorage, response.Code, response.Body.String())
	_, err := os.Stat(filepath.Join(cfg.Dir, cfg.ActiveFile))
	require.True(t, os.IsNotExist(err))
}

func TestLogIngestHandlerRotatesAndContinuesUploading(t *testing.T) {
	cfg := config.LogIngestConfig{
		Enabled:        true,
		AccessToken:    logIngestTestToken,
		Dir:            t.TempDir(),
		ActiveFile:     "info.log",
		BackupFile:     "info.log.1",
		MaxFileBytes:   5,
		MaxUploadBytes: 4,
	}
	fullCfg := &config.Config{LogIngest: cfg}
	logHandler := NewLogIngestHandler(service.NewLogIngestService(fullCfg), fullCfg)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1/integrations/log-files")
	group.Use(middleware.LogIngestAuth(cfg), middleware.RequestBodyLimit(cfg.RequestBodyLimitBytes()))
	group.POST("/ingest", logHandler.Ingest)

	activePath := filepath.Join(cfg.Dir, cfg.ActiveFile)
	backupPath := filepath.Join(cfg.Dir, cfg.BackupFile)
	require.NoError(t, os.WriteFile(activePath, []byte("1234"), 0o640))
	path := "/api/v1/integrations/log-files/ingest"

	first := serveLogRequest(router, multipartLogRequest(t, path, logIngestTestToken, []byte("ab")))
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	backup, err := os.ReadFile(backupPath)
	require.NoError(t, err)
	require.Equal(t, []byte("1234"), backup)
	active, err := os.ReadFile(activePath)
	require.NoError(t, err)
	require.Equal(t, []byte("ab"), active)

	second := serveLogRequest(router, multipartLogRequest(t, path, logIngestTestToken, []byte("c")))
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	active, err = os.ReadFile(activePath)
	require.NoError(t, err)
	require.Equal(t, []byte("abc"), active)
}

func TestLogIngestHandlerReturnsStorageUnavailable(t *testing.T) {
	blockingPath := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(blockingPath, []byte("x"), 0o600))
	cfg := config.LogIngestConfig{
		Enabled:        true,
		AccessToken:    logIngestTestToken,
		Dir:            blockingPath,
		ActiveFile:     "info.log",
		BackupFile:     "info.log.1",
		MaxFileBytes:   1024,
		MaxUploadBytes: 1024,
	}
	fullCfg := &config.Config{LogIngest: cfg}
	logHandler := NewLogIngestHandler(service.NewLogIngestService(fullCfg), fullCfg)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1/integrations/log-files")
	group.Use(middleware.LogIngestAuth(cfg), middleware.RequestBodyLimit(cfg.RequestBodyLimitBytes()))
	group.POST("/ingest", logHandler.Ingest)

	response := serveLogRequest(router, multipartLogRequest(t, "/api/v1/integrations/log-files/ingest", logIngestTestToken, []byte("content")))
	require.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
}

type errorHTTPReader struct{}

func (errorHTTPReader) Read([]byte) (int, error) {
	return 0, io.ErrUnexpectedEOF
}
