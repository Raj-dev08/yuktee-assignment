package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	vendorURL            = "http://localhost:9000/send"
	vendorRequestTimeout = 5 * time.Second
	maxBackoff           = 10 * time.Second
)

type notifyRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
	Message        string `json:"message"`
}

type vendorRequest struct {
	LeadID         string `json:"lead_id"`
	IdempotencyKey string `json:"idempotency_key"`
	Message        string `json:"message"`
}

type vendorResponse struct {
	Status          string `json:"status"`
	VendorMessageID string `json:"vendor_message_id"`
	Duplicate       bool   `json:"duplicate"`
	Error           string `json:"error"`
	RetryAfter      int    `json:"retry_after"`
}

type notificationResponse struct {
	LeadID          string `json:"lead_id"`
	IdempotencyKey  string `json:"idempotency_key"`
	VendorMessageID string `json:"vendor_message_id,omitempty"`
	Duplicate       bool   `json:"duplicate"`
}

type NotifyController struct {
	db *pgxpool.Pool
}

func NewNotifyController(db *pgxpool.Pool) *NotifyController {
	return &NotifyController{
		db: db,
	}
}

func (c *NotifyController) callVendor(
	ctx context.Context,
	leadID string,
	idempotencyKey string,
	message string,
) (*vendorResponse, int, time.Duration, error) {
	body := vendorRequest{
		LeadID:         leadID,
		IdempotencyKey: idempotencyKey,
		Message:        message,
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return nil, 0, 0, err
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		vendorURL,
		bytes.NewReader(raw),
	)
	if err != nil {
		return nil, 0, 0, err
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, 0, err
	}

	defer resp.Body.Close()

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, 0, err
	}

	var result vendorResponse

	if len(responseBody) > 0 {
		if err := json.Unmarshal(responseBody, &result); err != nil {
			return nil, resp.StatusCode, 0, fmt.Errorf(
				"invalid vendor response: %w",
				err,
			)
		}
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return &result,
			resp.StatusCode,
			time.Duration(result.RetryAfter) * time.Second,
			nil
	}

	return &result, resp.StatusCode, 0, nil
}

func (c *NotifyController) Notify(
	w http.ResponseWriter,
	r *http.Request,
) {
	leadID := strings.TrimPrefix(r.URL.Path, "/leads/")
	leadID = strings.TrimSuffix(leadID, "/notify")

	if leadID == "" {
		http.Error(w, "missing lead id", http.StatusBadRequest)
		return
	}

	var req notifyRequest

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if req.IdempotencyKey == "" {
		http.Error(w, "missing idempotency key", http.StatusBadRequest)
		return
	}

	if req.Message == "" {
		http.Error(w, "missing message", http.StatusBadRequest)
		return
	}

	ctx := r.Context()

	var vendorMessageID *string

	err := c.db.QueryRow(
		ctx,
		`
		SELECT vendor_message_id
		FROM lead_notifications
		WHERE lead_id = $1
		  AND idempotency_key = $2
		`,
		leadID,
		req.IdempotencyKey,
	).Scan(&vendorMessageID)

	if err == nil && vendorMessageID != nil {
		log.Printf(
			"[NOTIFY] duplicate lead=%s key=%s",
			leadID,
			req.IdempotencyKey,
		)

		writeJSON(
			w,
			http.StatusOK,
			notificationResponse{
				LeadID:          leadID,
				IdempotencyKey:  req.IdempotencyKey,
				VendorMessageID: *vendorMessageID,
				Duplicate:       true,
			},
		)

		return
	}

	if err != nil && err != pgx.ErrNoRows {
		log.Printf(
			"[NOTIFY] db check failed lead=%s key=%s err=%v",
			leadID,
			req.IdempotencyKey,
			err,
		)

		http.Error(
			w,
			"failed to check notification",
			http.StatusInternalServerError,
		)
		return
	}

	retryInterval := time.Second
	previousStatus := 0

	for {
		requestCtx, cancel := context.WithTimeout(
			ctx,
			vendorRequestTimeout,
		)

		startedAt := time.Now()

		result, statusCode, retryAfter, err := c.callVendor(
			requestCtx,
			leadID,
			req.IdempotencyKey,
			req.Message,
		)

		cancel()

		elapsed := time.Since(startedAt)

		if err != nil {
			if retryInterval < maxBackoff {
				retryInterval *= 2

				if retryInterval > maxBackoff {
					retryInterval = maxBackoff
				}
			}

			log.Printf(
				"[NOTIFY] error lead=%s key=%s retry=%s err=%v",
				leadID,
				req.IdempotencyKey,
				retryInterval,
				err,
			)

			if !sleepWithContext(ctx, retryInterval) {
				return
			}

			previousStatus = statusCode
			continue
		}

		if statusCode == http.StatusOK {
			_, err = c.db.Exec(
				ctx,
				`
				INSERT INTO lead_notifications (
					lead_id,
					idempotency_key,
					vendor_message_id
				)
				VALUES ($1, $2, $3)
				ON CONFLICT (lead_id, idempotency_key)
				DO UPDATE SET vendor_message_id = EXCLUDED.vendor_message_id
				`,
				leadID,
				req.IdempotencyKey,
				result.VendorMessageID,
			)

			if err != nil {
				log.Printf(
					"[NOTIFY] save failed lead=%s key=%s err=%v",
					leadID,
					req.IdempotencyKey,
					err,
				)

				http.Error(
					w,
					"vendor succeeded but failed to save result",
					http.StatusInternalServerError,
				)
				return
			}

			log.Printf(
				"[NOTIFY] success lead=%s key=%s vendor=%s duplicate=%t time=%s",
				leadID,
				req.IdempotencyKey,
				result.VendorMessageID,
				result.Duplicate,
				elapsed.Round(time.Millisecond),
			)

			writeJSON(
				w,
				http.StatusOK,
				notificationResponse{
					LeadID:          leadID,
					IdempotencyKey:  req.IdempotencyKey,
					VendorMessageID: result.VendorMessageID,
					Duplicate:       result.Duplicate,
				},
			)

			return
		}

		if statusCode == http.StatusTooManyRequests {
			retryInterval = retryAfter

			if retryInterval <= 0 {
				retryInterval = time.Second
			}

			log.Printf(
				"[NOTIFY] 429 lead=%s key=%s retry=%s",
				leadID,
				req.IdempotencyKey,
				retryInterval,
			)

			if !sleepWithContext(ctx, retryInterval) {
				return
			}

			previousStatus = statusCode
			continue
		}

		if statusCode == http.StatusServiceUnavailable {
			if previousStatus == http.StatusServiceUnavailable {
				retryInterval *= 2

				if retryInterval > maxBackoff {
					retryInterval = maxBackoff
				}
			} else {
				retryInterval = time.Second
			}

			log.Printf(
				"[NOTIFY] 503 lead=%s key=%s retry=%s",
				leadID,
				req.IdempotencyKey,
				retryInterval,
			)

			if !sleepWithContext(ctx, retryInterval) {
				return
			}

			previousStatus = statusCode
			continue
		}

		log.Printf(
			"[NOTIFY] failed lead=%s key=%s status=%d",
			leadID,
			req.IdempotencyKey,
			statusCode,
		)

		http.Error(
			w,
			"vendor request failed",
			http.StatusBadGateway,
		)

		return
	}
}

func sleepWithContext(
	ctx context.Context,
	duration time.Duration,
) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
