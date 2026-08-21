package services

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Raj-dev08/yuktee-assignment/internal/lib"
)

const (
	defaultLockTTL = 20 * time.Second
	maxLockTTL     = 80 * time.Second
	maxAttempts    = 3
)

type LeadController struct {
	db   *pgxpool.Pool
	lock *lib.RedisLock
}

func NewLeadController(
	db *pgxpool.Pool,
	lock *lib.RedisLock,
) *LeadController {
	return &LeadController{
		db:   db,
		lock: lock,
	}
}

type claimRequest struct {
	Token string `json:"token"`
}

type claimResponse struct {
	LeadID string `json:"lead_id"`
	Token  string `json:"token"`
	TTL    int64  `json:"ttl_seconds"`
}

func (c *LeadController) Claim(
	w http.ResponseWriter,
	r *http.Request,
) {
	leadID := strings.TrimPrefix(
		r.URL.Path,
		"/leads/",
	)

	leadID = strings.TrimSuffix(
		leadID,
		"/claim",
	)

	if leadID == "" {
		http.Error(
			w,
			"missing lead id",
			http.StatusBadRequest,
		)
		return
	}

	ctx := r.Context()

	var status string
	var attempts int
	var currentLeaseExpiresAt *time.Time

	/*
		Check the current PostgreSQL state.

		A processing lead is unavailable unless its
		PostgreSQL lease has already expired.
	*/
	err := c.db.QueryRow(
		ctx,
		`
		SELECT status, attempts, lease_expires_at
		FROM leads
		WHERE id = $1
		`,
		leadID,
	).Scan(
		&status,
		&attempts,
		&currentLeaseExpiresAt,
	)

	if err != nil {
		http.Error(
			w,
			"lead not found",
			http.StatusNotFound,
		)
		return
	}

	/*
		If processing and the lease has not expired,
		another worker still owns the lead.
	*/
	leaseExpired := status == "processing" &&
		currentLeaseExpiresAt != nil &&
		currentLeaseExpiresAt.Before(time.Now())

	if status != "available" && !leaseExpired {
		http.Error(
			w,
			"lead is not available",
			http.StatusConflict,
		)
		return
	}

	/*
		Do not allow a lead to be retried forever.

		This check happens before acquiring Redis.
	*/
	if attempts >= maxAttempts {
		_, err = c.db.Exec(
			ctx,
			`
			UPDATE leads
			SET
				status = 'failed',
				details = 'maximum attempts exceeded',
				updated_at = NOW()
			WHERE id = $1
			  AND (
				  status = 'available'
				  OR (
					  status = 'processing'
					  AND lease_expires_at < NOW()
				  )
			  )
			`,
			leadID,
		)

		if err != nil {
			http.Error(
				w,
				"failed to mark lead as failed",
				http.StatusInternalServerError,
			)
			return
		}

		http.Error(
			w,
			"lead has exceeded maximum attempts",
			http.StatusConflict,
		)
		return
	}

	/*
		Exponential lease:

		attempts = 0 -> 10 seconds
		attempts = 1 -> 20 seconds
		attempts = 2 -> 40 seconds
	*/
	lockTTL := defaultLockTTL * time.Duration(
		1<<attempts,
	)

	lockTTL = min(lockTTL, maxLockTTL)

	token := uuid.NewString()
	lockKey := "lead:" + leadID

	/*
		Redis is the actual mutual-exclusion mechanism.
	*/
	acquired, err := c.lock.Acquire(
		ctx,
		lockKey,
		token,
		lockTTL,
	)

	if err != nil {
		http.Error(
			w,
			"failed to acquire lock",
			http.StatusInternalServerError,
		)
		return
	}

	if !acquired {
		http.Error(
			w,
			"lead already claimed",
			http.StatusConflict,
		)
		return
	}

	/*
		We now own Redis.

		If PostgreSQL fails to record the claim,
		release the Redis lock.
	*/
	releaseOnFailure := true

	defer func() {
		if !releaseOnFailure {
			return
		}

		releaseCtx, cancel := context.WithTimeout(
			context.Background(),
			2*time.Second,
		)
		defer cancel()

		_ = c.lock.Release(
			releaseCtx,
			lockKey,
			token,
		)
	}()

	/*
		Calculate the exact PostgreSQL lease expiration
		using the same TTL as Redis.
	*/
	leaseExpiresAt := time.Now().Add(lockTTL)

	/*
		Atomically claim the lead.

		This supports both:

		1. available leads
		2. processing leads whose lease expired

		The WHERE clause is important because the initial
		SELECT happened before acquiring Redis.
	*/
	result, err := c.db.Exec(
		ctx,
		`
		UPDATE leads
		SET
			status = 'processing',
			acted_by = $1,
			attempts = attempts + 1,
			lease_expires_at = $2,
			updated_at = NOW()
		WHERE id = $3
		  AND attempts < $4
		  AND (
			  status = 'available'
			  OR (
				  status = 'processing'
				  AND lease_expires_at < NOW()
			  )
		  )
		`,
		token,
		leaseExpiresAt,
		leadID,
		maxAttempts,
	)

	if err != nil {
		// defer releases Redis.
		http.Error(
			w,
			"failed to claim lead",
			http.StatusInternalServerError,
		)
		return
	}

	if result.RowsAffected() != 1 {
		// defer releases Redis.
		http.Error(
			w,
			"lead is no longer available or maximum attempts reached",
			http.StatusConflict,
		)
		return
	}

	/*
		The durable PostgreSQL claim succeeded.

		From here the worker owns the lease.
	*/
	releaseOnFailure = false

	writeJSON(
		w,
		http.StatusOK,
		claimResponse{
			LeadID: leadID,
			Token:  token,
			TTL:    int64(lockTTL / time.Second),
		},
	)
}
func (c *LeadController) Release(
	w http.ResponseWriter,
	r *http.Request,
) {
	leadID := strings.TrimPrefix(
		r.URL.Path,
		"/leads/",
	)

	leadID = strings.TrimSuffix(
		leadID,
		"/release",
	)

	if leadID == "" {
		http.Error(
			w,
			"missing lead id",
			http.StatusBadRequest,
		)
		return
	}

	var req claimRequest

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(
			w,
			"invalid request body",
			http.StatusBadRequest,
		)
		return
	}

	if req.Token == "" {
		http.Error(
			w,
			"missing token",
			http.StatusBadRequest,
		)
		return
	}

	ctx := r.Context()
	lockKey := "lead:" + leadID

	/*
		First verify that this token still owns Redis.

		If its lease expired, we do not let the stale worker
		complete the lead.
	*/
	ownsLock, err := c.lock.Owns(
		ctx,
		lockKey,
		req.Token,
	)

	if err != nil {
		http.Error(
			w,
			"failed to verify lock ownership",
			http.StatusInternalServerError,
		)
		return
	}

	if !ownsLock {
		http.Error(
			w,
			"lease expired or token does not own lead",
			http.StatusConflict,
		)
		return
	}

	/*
		Complete the lead only if this token is still the
		recorded PostgreSQL owner.
	*/
	result, err := c.db.Exec(
		ctx,
		`
		UPDATE leads
		SET
			status = 'completed',
			updated_at = NOW()
		WHERE id = $1
		  AND acted_by = $2
		  AND status = 'processing'
		`,
		leadID,
		req.Token,
	)

	if err != nil {
		http.Error(
			w,
			"failed to complete lead",
			http.StatusInternalServerError,
		)
		return
	}

	if result.RowsAffected() != 1 {
		/*
			The token isn't the current PostgreSQL owner.

			Do not delete Redis because another worker may
			already own the lock.
		*/
		http.Error(
			w,
			"lead is not owned by this token",
			http.StatusConflict,
		)
		return
	}

	/*
		Work is complete.

		The Lua script only deletes the Redis lock if the
		token still matches the Redis value.
	*/
	err = c.lock.Release(
		ctx,
		lockKey,
		req.Token,
	)

	if err != nil {
		http.Error(
			w,
			"failed to release lock",
			http.StatusInternalServerError,
		)
		return
	}

	writeJSON(
		w,
		http.StatusOK,
		map[string]string{
			"status": "completed",
		},
	)
}

func writeJSON(
	w http.ResponseWriter,
	status int,
	value any,
) {
	w.Header().Set(
		"Content-Type",
		"application/json",
	)

	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(value)
}
