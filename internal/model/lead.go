package model

import "time"

type Lead struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	ActedBy   *string   `json:"acted_by,omitempty"`
	Details   *string   `json:"details,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
