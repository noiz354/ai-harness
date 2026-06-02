package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"harnessai/pkg/evaluator"
	"harnessai/pkg/state"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type ToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type InterceptorHandler struct {
	DB               *state.DBStore
	Evaluators       []evaluator.Evaluator
	SandboxURL       string
	Tracer           trace.Tracer
	ApprovalChannels sync.Map
}

func NewInterceptorHandler(db *state.DBStore, evals []evaluator.Evaluator, sandboxURL string, tracer trace.Tracer) *InterceptorHandler {
	return &InterceptorHandler{
		DB:               db,
		Evaluators:       evals,
		SandboxURL:       sandboxURL,
		Tracer:           tracer,
		ApprovalChannels: sync.Map{},
	}
}

func (h *InterceptorHandler) Intercept(w http.ResponseWriter, r *http.Request) {
	ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	ctx, span := h.Tracer.Start(ctx, "HarnessAI.Intercept")
	defer span.End()

	logger := slog.With("trace_id", span.SpanContext().TraceID().String())

	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"Method Not Allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		logger.Error("Failed to read incoming request body", "error", err)
		http.Error(w, `{"error":"Internal Server Error"}`, http.StatusInternalServerError)
		return
	}

	var jsonReq JSONRPCRequest
	if err := json.Unmarshal(body, &jsonReq); err != nil {
		logger.Error("Failed to decode JSON-RPC structure", "error", err)
		http.Error(w, `{"error":"Malformed JSON-RPC Body"}`, http.StatusBadRequest)
		return
	}

	// Route non-tool call interactions downstream directly
	if jsonReq.Method != "tools/call" {
		h.passThrough(ctx, w, body, logger)
		return
	}

	var params ToolCallParams
	if err := json.Unmarshal(jsonReq.Params, &params); err != nil {
		logger.Error("Failed to unpack tool parameters", "error", err)
		http.Error(w, `{"error":"Invalid Tool Params"}`, http.StatusBadRequest)
		return
	}

	decisionHeuristics := r.Header.Get("X-Agent-Heuristics")
	span.SetAttributes(
		attribute.String("agent.tool_name", params.Name),
		attribute.String("agent.heuristics", decisionHeuristics),
	)

	execID, err := h.DB.CreateExecution(ctx, span.SpanContext().TraceID().String(), span.SpanContext().SpanID().String(), params.Name, params.Arguments, decisionHeuristics)
	if err != nil {
		logger.Error("Failed to write baseline execution log", "error", err)
		http.Error(w, `{"error":"Database Logging Failure"}`, http.StatusInternalServerError)
		return
	}

	// Execute Pipeline Evaluators
	err = h.DB.UpdateState(ctx, execID, "EVALUATING")
	if err != nil {
		logger.Error("Failed to transition state", "id", execID, "error", err)
	}

	isSafe := true
	maxScore := 0.0
	var riskAnalysis string

	for _, eval := range h.Evaluators {
		score, comments, evalErr := eval.Evaluate(ctx, params.Name, params.Arguments)
		if evalErr != nil {
			logger.Error("Evaluation failure on module execution", "eval_name", eval.Name(), "error", evalErr)
			isSafe = false
			riskAnalysis += fmt.Sprintf("[%s Failure: %v] ", eval.Name(), evalErr)
			break
		}
		if score > maxScore {
			maxScore = score
		}
		if score >= 0.70 { // Defined High Risk Threshold
			isSafe = false
			riskAnalysis += fmt.Sprintf("[%s Risk Flagged: %s] ", eval.Name(), comments)
		}
	}

	err = h.DB.UpdateRiskScore(ctx, execID, maxScore)
	if err != nil {
		logger.Error("Failed to track evaluation metrics", "id", execID, "error", err)
	}

	if !isSafe {
		logger.Warn("Unsafe tool execution flagged. Moving to approval holding state.", "id", execID, "tool", params.Name, "risk_score", maxScore)
		err = h.DB.UpdateStateWithReason(ctx, execID, "PENDING_APPROVAL", riskAnalysis)
		if err != nil {
			logger.Error("Failed updating execution record to PENDING_APPROVAL", "id", execID, "error", err)
		}

		approvalChan := make(chan bool, 1)
		h.ApprovalChannels.Store(execID, approvalChan)
		defer h.ApprovalChannels.Delete(execID)

		// Wait block with context timeout control
		select {
		case <-ctx.Done():
			logger.Warn("Execution lifetime expired while waiting for manual review", "id", execID)
			_ = h.DB.UpdateStateWithReason(context.Background(), execID, "REJECTED", "Gateway context timeout expired.")
			http.Error(w, `{"error":"Gateway timeout expired. Execution Rejected."}`, http.StatusGatewayTimeout)
			return
		case approved := <-approvalChan:
			if !approved {
				logger.Warn("Human administrator explicitly rejected execution payload", "id", execID)
				http.Error(w, `{"error":"Execution explicitly rejected by administrator"}`, http.StatusForbidden)
				return
			}
		}
	} else {
		err = h.DB.UpdateState(ctx, execID, "APPROVED")
		if err != nil {
			logger.Error("Failed to record transaction state change to APPROVED", "id", execID, "error", err)
		}
	}

	// Safe dispatch path inside Isolated Sandbox Environment
	h.executeVettedCommand(ctx, w, execID, params, logger)
}

func (h *InterceptorHandler) passThrough(ctx context.Context, w http.ResponseWriter, body []byte, logger *slog.Logger) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.SandboxURL, bytes.NewBuffer(body))
	if err != nil {
		logger.Error("Failed to marshal downstream routing call", "error", err)
		http.Error(w, `{"error":"Internal Gateway Processing Failure"}`, http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		logger.Error("Downstream network request failure", "error", err)
		http.Error(w, `{"error":"Downstream Sandbox Down"}`, http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (h *InterceptorHandler) executeVettedCommand(ctx context.Context, w http.ResponseWriter, execID string, params ToolCallParams, logger *slog.Logger) {
	err := h.DB.UpdateState(ctx, execID, "EXECUTING")
	if err != nil {
		logger.Error("Failed status transition to EXECUTING", "id", execID, "error", err)
	}

	sandboxReqBody, err := json.Marshal(map[string]interface{}{
		"execution_id": execID,
		"tool":         params.Name,
		"arguments":    params.Arguments,
	})
	if err != nil {
		logger.Error("Failed marshaling transaction parameters for sandbox routing", "error", err)
		_ = h.DB.UpdateState(ctx, execID, "REJECTED")
		http.Error(w, `{"error":"Configuration serialization error"}`, http.StatusInternalServerError)
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.SandboxURL+"/execute", bytes.NewBuffer(sandboxReqBody))
	if err != nil {
		logger.Error("Sandbox call initialization failure", "error", err)
		_ = h.DB.UpdateState(ctx, execID, "REJECTED")
		http.Error(w, `{"error":"Downstream configuration initialization failure"}`, http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		logger.Error("Container sandbox routing failed to respond", "error", err)
		_ = h.DB.UpdateState(ctx, execID, "REJECTED")
		http.Error(w, `{"error":"Execution environment failed to respond"}`, http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		logger.Error("Sandbox response read failed", "error", err)
		_ = h.DB.UpdateState(ctx, execID, "REJECTED")
		http.Error(w, `{"error":"Execution processing failure"}`, http.StatusInternalServerError)
		return
	}

	type SandboxResponse struct {
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		ExitCode int    `json:"exit_code"`
	}

	var sandResp SandboxResponse
	if err := json.Unmarshal(respBody, &sandResp); err != nil {
		logger.Error("Error deserializing execution engine results", "error", err)
		_ = h.DB.UpdateState(ctx, execID, "REJECTED")
		http.Error(w, `{"error":"Malformed runtime response metadata"}`, http.StatusInternalServerError)
		return
	}

	err = h.DB.FinalizeExecution(ctx, execID, sandResp.Stdout, sandResp.Stderr, sandResp.ExitCode)
	if err != nil {
		logger.Error("Failed persisting runtime metrics inside state base", "id", execID, "error", err)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(respBody)
}

func (h *InterceptorHandler) ResolveApproval(execID string, approved bool) bool {
	ch, found := h.ApprovalChannels.Load(execID)
	if !found {
		return false
	}
	select {
	case ch.(chan bool) <- approved:
		return true
	default:
		return false
	}
}
