package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

type securityExtractorReference struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type securityExtractorTestRequest struct {
	ScriptID  string `json:"script_id" binding:"required"`
	TimeoutMS int    `json:"timeout_ms"`
	Protocol  string `json:"protocol"`
	Model     string `json:"model"`
	Body      string `json:"body"`
}

type securityExtractorTestResponse struct {
	Status          string   `json:"status"`
	NormalizedText  string   `json:"normalized_text,omitempty"`
	Error           string   `json:"error,omitempty"`
	Stderr          string   `json:"stderr,omitempty"`
	FallbackPreview string   `json:"fallback_preview,omitempty"`
	FallbackUsed    bool     `json:"fallback_used"`
	LatencyMS       int64    `json:"latency_ms"`
	OutputBytes     int      `json:"output_bytes"`
	Arguments       []string `json:"arguments"`
}

func (h *GroupHandler) ListSecurityExtractorScripts(c *gin.Context) {
	if h.securityExtractorStore == nil {
		response.Error(c, http.StatusServiceUnavailable, "security extractor unavailable")
		return
	}
	scripts, err := h.securityExtractorStore.List(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, scripts)
}

func (h *GroupHandler) UploadSecurityExtractorScript(c *gin.Context) {
	if h.securityExtractorStore == nil {
		response.Error(c, http.StatusServiceUnavailable, "security extractor unavailable")
		return
	}
	header, err := c.FormFile("file")
	if err != nil {
		response.BadRequest(c, "Missing extractor script file")
		return
	}
	file, err := header.Open()
	if err != nil {
		response.BadRequest(c, "Cannot open extractor script file")
		return
	}
	defer file.Close()

	arguments := []string{"%{script_path}"}
	if raw := strings.TrimSpace(c.PostForm("arguments")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &arguments); err != nil {
			response.BadRequest(c, "arguments must be a JSON string array")
			return
		}
	}
	outputFormat := strings.TrimSpace(c.PostForm("output_format"))
	if outputFormat == "" {
		outputFormat = service.SecurityExtractorOutputText
	}
	metadata, err := h.securityExtractorStore.Upload(c.Request.Context(), file, header.Filename, arguments, outputFormat)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, metadata)
}

func (h *GroupHandler) DeleteSecurityExtractorScript(c *gin.Context) {
	if h.securityExtractorStore == nil {
		response.Error(c, http.StatusServiceUnavailable, "security extractor unavailable")
		return
	}
	scriptID := strings.TrimSpace(c.Param("script_id"))
	if scriptID == "" {
		response.BadRequest(c, "Invalid script ID")
		return
	}
	references, err := h.securityExtractorReferences(c.Request.Context(), scriptID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if len(references) > 0 {
		names := make([]string, 0, len(references))
		for _, reference := range references {
			names = append(names, reference.Name)
		}
		response.Error(c, http.StatusConflict, "SCRIPT_IN_USE: script is referenced by groups: "+strings.Join(names, ", "))
		return
	}
	if err := h.securityExtractorStore.Delete(c.Request.Context(), scriptID); err != nil {
		if errors.Is(err, service.ErrSecurityExtractorScriptNotFound) {
			response.Error(c, http.StatusNotFound, "SCRIPT_NOT_FOUND")
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, map[string]bool{"deleted": true})
}

func (h *GroupHandler) TestSecurityExtractorScript(c *gin.Context) {
	if h.securityExtractorStore == nil || h.securityExtractor == nil {
		response.Error(c, http.StatusServiceUnavailable, "security extractor unavailable")
		return
	}
	groupID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || groupID <= 0 {
		response.BadRequest(c, "Invalid group ID")
		return
	}
	var req securityExtractorTestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid security extractor test request: "+err.Error())
		return
	}
	if strings.TrimSpace(req.ScriptID) == "" {
		response.BadRequest(c, "script_id is required")
		return
	}
	metadata, err := h.securityExtractorStore.Get(c.Request.Context(), strings.TrimSpace(req.ScriptID))
	if err != nil {
		if errors.Is(err, service.ErrSecurityExtractorScriptNotFound) {
			response.Error(c, http.StatusNotFound, "SCRIPT_NOT_FOUND")
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	timeoutMS := req.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = 300
	}
	config := domain.SecurityCheckExtractorConfig{
		Enabled:      true,
		ScriptID:     metadata.ScriptID,
		ScriptSHA256: metadata.SHA256,
		TimeoutMS:    timeoutMS,
	}
	protocol := strings.TrimSpace(req.Protocol)
	if protocol == "" {
		protocol = "openai_chat"
	}
	output, extractErr := h.securityExtractor.Extract(c.Request.Context(), config, service.SecurityCheckExtractorInput{
		Body:      []byte(req.Body),
		Protocol:  protocol,
		GroupID:   groupID,
		Model:     strings.TrimSpace(req.Model),
		RequestID: c.GetHeader("X-Request-ID"),
	})
	testResult := securityExtractorTestResponse{
		Status:      h.securityExtractor.Status(output, extractErr),
		LatencyMS:   output.Latency.Milliseconds(),
		OutputBytes: output.OutputBytes,
		Arguments:   output.ArgumentList,
		Stderr:      output.Stderr,
	}
	if extractErr != nil {
		testResult.Error = extractErr.Error()
		testResult.FallbackUsed = true
		if fallback, err := service.FormatSecurityCheckText(protocol, []byte(req.Body)); err == nil {
			testResult.FallbackPreview = fallback
		}
	} else {
		testResult.NormalizedText = output.Text
	}
	response.Success(c, testResult)
}

func (h *GroupHandler) securityExtractorReferences(ctx context.Context, scriptID string) ([]securityExtractorReference, error) {
	if h.adminService == nil {
		return nil, errors.New("admin service unavailable")
	}
	const pageSize = 200
	references := make([]securityExtractorReference, 0)
	for page := 1; ; page++ {
		groups, total, err := h.adminService.ListGroups(ctx, page, pageSize, "", "", "", nil, "", "")
		if err != nil {
			return nil, err
		}
		for _, group := range groups {
			extractor := domain.NormalizeSecurityCheckConfig(group.SecurityCheckConfig).Extractor
			if extractor.Enabled && extractor.ScriptID == scriptID {
				references = append(references, securityExtractorReference{ID: group.ID, Name: group.Name})
			}
		}
		if int64(page*pageSize) >= total || len(groups) == 0 {
			return references, nil
		}
	}
}
