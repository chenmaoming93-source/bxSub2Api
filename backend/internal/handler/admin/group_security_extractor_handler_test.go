package admin

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSecurityExtractorAdminLifecycleAndReferences(t *testing.T) {
	pythonPath := securityExtractorHandlerPythonPath(t)
	cfg := config.SingGuardExtractorConfig{
		Directory:      t.TempDir(),
		PythonPath:     pythonPath,
		MaxUploadBytes: 16384,
		MaxInputBytes:  1024 * 1024,
		MaxOutputBytes: 16384,
		MaxConcurrency: 2,
	}
	scripts, err := service.NewSecurityCheckExtractorScriptService(cfg)
	require.NoError(t, err)
	extractor := service.NewSecurityCheckExtractorService(scripts, cfg)
	adminService := newStubAdminService()
	handler := NewGroupHandler(adminService, nil, nil)
	handler.SetSecurityExtractorDependencies(scripts, extractor)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/groups/security-check/extractor/scripts", handler.ListSecurityExtractorScripts)
	router.POST("/groups/security-check/extractor/scripts", handler.UploadSecurityExtractorScript)
	router.DELETE("/groups/security-check/extractor/scripts/:script_id", handler.DeleteSecurityExtractorScript)
	router.POST("/groups/:id/security-check/extractor/test", handler.TestSecurityExtractorScript)
	router.PUT("/groups/:id/security-check", handler.UpdateSecurityCheck)

	invalidUpdate := httptest.NewRequest(http.MethodPut, "/groups/2/security-check", strings.NewReader(`{
		"enabled":true,
		"rules":[{"dimension":"Prompt_Injection_and_Jailbreak","threshold":0.8,"action":"block"}],
		"timeout_ms":500,
		"exception_action":"allow",
		"collect_enabled":false,
		"sample_rate":10,
		"extractor":{"enabled":true,"script_id":"extractor-00000000000000000000000000000000","script_sha256":"0000000000000000000000000000000000000000000000000000000000000000","timeout_ms":300},
		"version":1
	}`))
	invalidUpdate.Header.Set("Content-Type", "application/json")
	invalidRecorder := httptest.NewRecorder()
	router.ServeHTTP(invalidRecorder, invalidUpdate)
	require.Equal(t, http.StatusBadRequest, invalidRecorder.Code, invalidRecorder.Body.String())

	upload := securityExtractorMultipartRequest(t, []byte(`print("handler output")`), `["%{script_path}"]`, "text")
	uploadRecorder := httptest.NewRecorder()
	router.ServeHTTP(uploadRecorder, upload)
	require.Equal(t, http.StatusOK, uploadRecorder.Code, uploadRecorder.Body.String())
	var uploadEnvelope struct {
		Data service.SecurityCheckExtractorScriptMetadata `json:"data"`
	}
	require.NoError(t, json.Unmarshal(uploadRecorder.Body.Bytes(), &uploadEnvelope))
	require.NotEmpty(t, uploadEnvelope.Data.ScriptID)

	testRequest := httptest.NewRequest(http.MethodPost, "/groups/2/security-check/extractor/test", strings.NewReader(`{
		"script_id":"`+uploadEnvelope.Data.ScriptID+`",
		"timeout_ms":1000,
		"protocol":"openai_chat",
		"body":"{\"messages\":[{\"role\":\"user\",\"content\":\"hello\"}]}"
	}`))
	testRequest.Header.Set("Content-Type", "application/json")
	testRecorder := httptest.NewRecorder()
	router.ServeHTTP(testRecorder, testRequest)
	require.Equal(t, http.StatusOK, testRecorder.Code, testRecorder.Body.String())
	require.Contains(t, testRecorder.Body.String(), "handler output")

	failingUpload := securityExtractorMultipartRequest(t, []byte(`raise SystemExit(2)`), `["%{script_path}"]`, "text")
	failingUploadRecorder := httptest.NewRecorder()
	router.ServeHTTP(failingUploadRecorder, failingUpload)
	require.Equal(t, http.StatusOK, failingUploadRecorder.Code, failingUploadRecorder.Body.String())
	var failingUploadEnvelope struct {
		Data service.SecurityCheckExtractorScriptMetadata `json:"data"`
	}
	require.NoError(t, json.Unmarshal(failingUploadRecorder.Body.Bytes(), &failingUploadEnvelope))
	failingTestRequest := httptest.NewRequest(http.MethodPost, "/groups/2/security-check/extractor/test", strings.NewReader(`{
		"script_id":"`+failingUploadEnvelope.Data.ScriptID+`",
		"timeout_ms":1000,
		"protocol":"openai_chat",
		"body":"{\"messages\":[{\"role\":\"user\",\"content\":\"fallback preview\"}]}"
	}`))
	failingTestRequest.Header.Set("Content-Type", "application/json")
	failingTestRecorder := httptest.NewRecorder()
	router.ServeHTTP(failingTestRecorder, failingTestRequest)
	require.Equal(t, http.StatusOK, failingTestRecorder.Code, failingTestRecorder.Body.String())
	require.Contains(t, failingTestRecorder.Body.String(), `"fallback_used":true`)
	require.Contains(t, failingTestRecorder.Body.String(), "fallback preview")

	adminService.groups[0].SecurityCheckConfig = domain.DefaultSecurityCheckConfig()
	adminService.groups[0].SecurityCheckConfig.Extractor = domain.SecurityCheckExtractorConfig{
		Enabled:      true,
		ScriptID:     uploadEnvelope.Data.ScriptID,
		ScriptSHA256: uploadEnvelope.Data.SHA256,
		TimeoutMS:    300,
	}
	deleteRecorder := httptest.NewRecorder()
	router.ServeHTTP(deleteRecorder, httptest.NewRequest(http.MethodDelete, "/groups/security-check/extractor/scripts/"+uploadEnvelope.Data.ScriptID, nil))
	require.Equal(t, http.StatusConflict, deleteRecorder.Code, deleteRecorder.Body.String())
	require.Contains(t, deleteRecorder.Body.String(), "group")

	adminService.groups[0].SecurityCheckConfig.Extractor = domain.SecurityCheckExtractorConfig{}
	deleteRecorder = httptest.NewRecorder()
	router.ServeHTTP(deleteRecorder, httptest.NewRequest(http.MethodDelete, "/groups/security-check/extractor/scripts/"+uploadEnvelope.Data.ScriptID, nil))
	require.Equal(t, http.StatusOK, deleteRecorder.Code, deleteRecorder.Body.String())
}

func securityExtractorMultipartRequest(t *testing.T, script []byte, arguments, outputFormat string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("file", "extractor.py")
	require.NoError(t, err)
	_, err = file.Write(script)
	require.NoError(t, err)
	require.NoError(t, writer.WriteField("arguments", arguments))
	require.NoError(t, writer.WriteField("output_format", outputFormat))
	require.NoError(t, writer.Close())
	request := httptest.NewRequest(http.MethodPost, "/groups/security-check/extractor/scripts", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func securityExtractorHandlerPythonPath(t *testing.T) string {
	t.Helper()
	for _, candidate := range []string{"python3", "python"} {
		path, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		output, err := exec.Command(path, "--version").CombinedOutput()
		if err == nil && strings.Contains(string(output), "Python ") {
			return path
		}
	}
	t.Skip("python3/python is not available")
	return ""
}
