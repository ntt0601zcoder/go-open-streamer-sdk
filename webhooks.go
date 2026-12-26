package openstreamer

import (
	"context"
	"net/http"
	"time"
)

// WebhooksService reads the state of the webhook targets and tests them. The targets are edited in the
// config. The package webhook of this module receives what they are sent.
type WebhooksService interface {
	// Status returns the state of the targets.
	Status(ctx context.Context) (*WebhooksStatus, error)

	// Test queues an [EventWebhookTest] for one target, and returns the event's ID. The target's status shows
	// whether it was delivered.
	Test(ctx context.Context, name string) (eventID string, err error)
}

type webhooksService struct{ c *core }

const webhooksPath = "/api/v1/webhooks"

// WebhooksStatus is the state of the webhook targets and of the event bus.
type WebhooksStatus struct {
	Targets []WebhookTargetStatus `json:"targets"` // in the order of the config
	Events  EventStats            `json:"events"`
}

// WebhookTargetStatus is the state of one target.
type WebhookTargetStatus struct {
	Name            string    `json:"name"`
	Kind            string    `json:"kind"`   // http or file
	Target          string    `json:"target"` // the URL's origin, or the file's path
	Disabled        bool      `json:"disabled"`
	Queued          int64     `json:"queued"`
	Delivered       int64     `json:"delivered"`
	Failures        int64     `json:"failures"`
	Dropped         int64     `json:"dropped"`
	LastError       string    `json:"last_error,omitempty"`
	LastErrorAt     time.Time `json:"last_error_at"`
	LastDeliveredAt time.Time `json:"last_delivered_at"`
}

// EventStats counts the server's events since it started.
type EventStats struct {
	Published int64 `json:"published"`
	Dropped   int64 `json:"dropped"`
}

func (s *webhooksService) Status(ctx context.Context) (*WebhooksStatus, error) {
	var out WebhooksStatus
	if _, err := s.c.get(ctx, webhooksPath, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *webhooksService) Test(ctx context.Context, name string) (eventID string, err error) {
	seg, err := segment("webhook target name", name)
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	_, err = s.c.do(ctx, call{method: http.MethodPost, path: webhooksPath + "/" + seg + "/test"}, &out)
	return out.ID, err
}
