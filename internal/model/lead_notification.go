package model

type LeadNotification struct {
	LeadID          string  `json:"lead_id"`
	IdempotencyKey  string  `json:"idempotency_key"`
	VendorMessageID *string `json:"vendor_message_id,omitempty"`
}
