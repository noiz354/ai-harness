package state

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/lib/pq"
)

type DBStore struct {
	db *sql.DB
}

func NewDBStore(dataSourceName string) (*DBStore, error) {
	db, err := sql.Open("postgres", dataSourceName)
	if err != nil {
		return nil, fmt.Errorf("error opening database pool connection: %w", err)
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(30 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("database connectivity check failure: %w", err)
	}

	return &DBStore{db: db}, nil
}

func (s *DBStore) Close() error {
	return s.db.Close()
}

func (s *DBStore) CreateExecution(ctx context.Context, traceID, spanID, toolName string, arguments []byte, heuristics string) (string, error) {
	query := `
		INSERT INTO agent_executions (trace_id, span_id, tool_name, arguments, decision_heuristics, state)
		VALUES ($1, $2, $3, $4, $5, 'RECEIVED')
		RETURNING id;
	`
	var id string
	err := s.db.QueryRowContext(ctx, query, traceID, spanID, toolName, arguments, heuristics).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("failed executing creation block: %w", err)
	}
	return id, nil
}

func (s *DBStore) UpdateState(ctx context.Context, id, state string) error {
	query := `
		UPDATE agent_executions
		SET state = $1::agent_state, updated_at = NOW()
		WHERE id = $2;
	`
	res, err := s.db.ExecContext(ctx, query, state, id)
	if err != nil {
		return fmt.Errorf("failed updating tracking state for execution row %s: %w", id, err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return fmt.Errorf("execution row %s not found in status update routine", id)
	}
	return nil
}

func (s *DBStore) UpdateRiskScore(ctx context.Context, id string, riskScore float64) error {
	query := `
		UPDATE agent_executions
		SET risk_score = $1, updated_at = NOW()
		WHERE id = $2;
	`
	_, err := s.db.ExecContext(ctx, query, riskScore, id)
	return err
}

func (s *DBStore) UpdateStateWithReason(ctx context.Context, id, state, reason string) error {
	query := `
		UPDATE agent_executions
		SET state = $1::agent_state, rejection_reason = $2, updated_at = NOW()
		WHERE id = $3;
	`
	_, err := s.db.ExecContext(ctx, query, state, reason, id)
	return err
}

func (s *DBStore) FinalizeExecution(ctx context.Context, id, stdout, stderr string, exitCode int) error {
	query := `
		UPDATE agent_executions
		SET state = 'COMPLETED', stdout = $1, stderr = $2, exit_code = $3, updated_at = NOW()
		WHERE id = $4;
	`
	_, err := s.db.ExecContext(ctx, query, stdout, stderr, exitCode, id)
	return err
}

func (s *DBStore) VerifyAndApprove(ctx context.Context, id string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var currentState string
	selectForUpdate := `
		SELECT state FROM agent_executions
		WHERE id = $1 FOR UPDATE;
	`
	err = tx.QueryRowContext(ctx, selectForUpdate, id).Scan(&currentState)
	if err != nil {
		return false, err
	}

	if currentState != "PENDING_APPROVAL" {
		return false, fmt.Errorf("invalid action: execution row %s is in %s state, not PENDING_APPROVAL", id, currentState)
	}

	updateQuery := `
		UPDATE agent_executions
		SET state = 'APPROVED', updated_at = NOW()
		WHERE id = $1;
	`
	_, err = tx.ExecContext(ctx, updateQuery, id)
	if err != nil {
		return false, err
	}

	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
