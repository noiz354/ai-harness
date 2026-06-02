package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"harnessai/pkg/evaluator"
	"harnessai/pkg/gateway"
	"harnessai/pkg/state"
	"harnessai/pkg/telemetry"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	dbURI := os.Getenv("DATABASE_URL")
	if dbURI == "" {
		dbURI = "postgresql://postgres:postgres@localhost:5432/harnessai?sslmode=disable"
	}

	sandboxURL := os.Getenv("SANDBOX_URL")
	if sandboxURL == "" {
		sandboxURL = "http://localhost:8001"
	}

	dbStore, err := state.NewDBStore(dbURI)
	if err != nil {
		logger.Error("Database bootstrapping failure", "error", err)
		os.Exit(1)
	}
	defer dbStore.Close()

	tp, err := telemetry.InitTracer("HarnessAI-Gateway")
	if err != nil {
		logger.Error("OTel tracking instantiation error", "error", err)
		os.Exit(1)
	}
	defer func() {
		if err := tp.Shutdown(context.Background()); err != nil {
			logger.Error("Error terminating tracing service", "error", err)
		}
	}()

	evals := []evaluator.Evaluator{
		evaluator.NewCommandSanitizationEvaluator(),
		evaluator.NewNetworkDestinationEvaluator(),
	}

	handler := gateway.NewInterceptorHandler(dbStore, evals, sandboxURL, tp.Tracer("gateway-interceptor"))

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/harness/intercept", handler.Intercept)
	mux.HandleFunc("/api/v1/harness/approve/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"Method Not Allowed"}`, http.StatusMethodNotAllowed)
			return
		}

		pathParts := r.URL.Path
		id := pathParts[len("/api/v1/harness/approve/"):]
		if id == "" {
			http.Error(w, `{"error":"Missing execution parameter id"}`, http.StatusBadRequest)
			return
		}

		type approvalPayload struct {
			Approved bool `json:"approved"`
		}

		var payload approvalPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, `{"error":"Invalid payload"}`, http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		if payload.Approved {
			ok, err := dbStore.VerifyAndApprove(ctx, id)
			if err != nil {
				logger.Error("State validation failure during approval", "id", id, "error", err)
				http.Error(w, fmt.Sprintf(`{"error":"Verification Failed: %v"}`, err), http.StatusConflict)
				return
			}
			if !ok {
				http.Error(w, `{"error":"Unable to approve step execution"}`, http.StatusInternalServerError)
				return
			}
		} else {
			err := dbStore.UpdateStateWithReason(ctx, id, "REJECTED", "Administrator manual veto applied via security control board.")
			if err != nil {
				logger.Error("Failed to persist human rejection decision status", "id", id, "error", err)
				http.Error(w, `{"error":"Database logging failure during rejection update"}`, http.StatusInternalServerError)
				return
			}
		}

		resOk := handler.ResolveApproval(id, payload.Approved)
		if !resOk {
			logger.Warn("Approval update received for non-existent or expired trace ID queue reference", "id", id)
			http.Error(w, `{"error":"Trace session registration not active or expired."}`, http.StatusNotFound)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success"}`))
	})

	server := &http.Server{
		Addr:         ":8000",
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	go func() {
		logger.Info("HarnessAI Proxy Gateway starting service execution", "listen_addr", server.Addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("Gateway critical runtime shutdown error", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	logger.Info("Initiating graceful shutdown sequence")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("Critical failure during graceful gateway termination", "error", err)
	}
	logger.Info("HarnessAI system service execution cleanly terminated")
}
