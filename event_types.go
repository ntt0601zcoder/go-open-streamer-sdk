package openstreamer

import (
	"encoding/json"
	"fmt"
	"time"
)

// EventType is the type of an [Event].
type EventType string

// The events of the server. The comment names the type of the event's data, for [Event.DecodeData], when
// it has any. The session events are opt-in: the pattern "*" leaves them out.
const (
	EventServerStarted      EventType = "server.started" // ServerStartedData
	EventServerStopping     EventType = "server.stopping"
	EventConfigApplied      EventType = "config.applied"       // ConfigAppliedData
	EventConfigReloadFailed EventType = "config.reload_failed" // FailureData
	EventTLSReloaded        EventType = "tls.reloaded"         // TLSReloadedData
	EventTLSReloadFailed    EventType = "tls.reload_failed"    // FailureData
	EventStreamCreated      EventType = "stream.created"       // StreamCreatedData
	EventStreamUpdated      EventType = "stream.updated"       // StreamUpdatedData
	EventStreamDeleted      EventType = "stream.deleted"       // StreamDeletedData
	EventStreamStarted      EventType = "stream.started"
	EventStreamStopped      EventType = "stream.stopped"
	EventStreamFailed       EventType = "stream.failed"      // StreamFailedData
	EventStreamRestarted    EventType = "stream.restarted"   // ReasonData; needs v2.0.1
	EventInputActive        EventType = "input.active"       // InputActiveData
	EventInputSwitched      EventType = "input.switched"     // InputSwitchedData
	EventInputFailed        EventType = "input.failed"       // InputFailedData
	EventTranscoderStarted  EventType = "transcoder.started" // TranscoderStartedData
	EventTranscoderExited   EventType = "transcoder.exited"  // TranscoderExitedData
	EventPushConnected      EventType = "push.connected"     // PushConnectedData
	EventPushFailed         EventType = "push.failed"        // PushFailedData
	EventSessionStarted     EventType = "session.started"    // SessionStartedData
	EventSessionEnded       EventType = "session.ended"      // SessionEndedData
	EventSessionRefused     EventType = "session.refused"    // SessionRefusedData; needs v2.0.1
	EventRecordingStarted   EventType = "recording.started"
	EventRecordingStopped   EventType = "recording.stopped" // ReasonData
	EventRecordingDropped   EventType = "recording.dropped" // ReasonData
	EventWebhookTest        EventType = "webhook.test"      // WebhookTestData; to a webhook only

	// EventReset is no event of the server: the feed says with it that events may be missing from here on
	// back, so read again whatever you keep. Only [EventsService.Subscribe] yields it.
	EventReset EventType = "reset"
)

// Event is one event of the server, from the feed or a webhook. Later servers add types and fields, so
// ignore a type you do not know.
type Event struct {
	Version int             `json:"version"`
	ID      string          `json:"id"`     // unique across restarts
	Seq     int64           `json:"seq"`    // the order within one run of the server
	Server  string          `json:"server"` // the server's host name
	Type    EventType       `json:"type"`
	Time    time.Time       `json:"time"`
	Stream  string          `json:"stream"` // "" for an event of the server as a whole
	Data    json.RawMessage `json:"data"`
}

// DecodeData decodes the event's data into v, a pointer to the type that the event's constant names.
func (e Event) DecodeData(v any) error {
	if err := json.Unmarshal(e.Data, v); err != nil {
		return fmt.Errorf("openstreamer: decode the data of a %s event: %w", e.Type, err)
	}
	return nil
}

// ServerStartedData is the data of [EventServerStarted].
type ServerStartedData struct {
	Version string `json:"version"`
}

// ConfigAppliedData is the data of [EventConfigApplied].
type ConfigAppliedData struct {
	Source          string   `json:"source"` // api or file
	ETag            string   `json:"etag"`
	RestartRequired []string `json:"restart_required"`
}

// FailureData is the data of [EventConfigReloadFailed] and [EventTLSReloadFailed].
type FailureData struct {
	Error string `json:"error"`
}

// TLSReloadedData is the data of [EventTLSReloaded].
type TLSReloadedData struct {
	NotAfter time.Time `json:"not_after"`
	Names    []string  `json:"names"`
}

// StreamCreatedData is the data of [EventStreamCreated].
type StreamCreatedData struct {
	Disabled bool   `json:"disabled"`
	Runtime  bool   `json:"runtime"`
	Template string `json:"template"` // of a runtime stream
}

// StreamUpdatedData is the data of [EventStreamUpdated].
type StreamUpdatedData struct {
	Applied Applied `json:"applied"`
}

// StreamDeletedData is the data of [EventStreamDeleted].
type StreamDeletedData struct {
	Runtime bool   `json:"runtime"`
	Reason  string `json:"reason"` // of a runtime stream: idle, replaced, template_removed or limit
}

// StreamFailedData is the data of [EventStreamFailed].
type StreamFailedData struct {
	Error     string `json:"error"`
	Restarts  int64  `json:"restarts"`
	RetryInMS int64  `json:"retry_in_ms"`
}

// ReasonData is the data of [EventStreamRestarted], [EventRecordingStopped] and [EventRecordingDropped].
type ReasonData struct {
	Reason string `json:"reason"`
}

// InputActiveData is the data of [EventInputActive].
type InputActiveData struct {
	Input int    `json:"input"` // the index, from 0
	URL   string `json:"url"`
}

// InputSwitchedData is the data of [EventInputSwitched].
type InputSwitchedData struct {
	From   int    `json:"from"` // -1 when an edit removed that input
	To     int    `json:"to"`
	URL    string `json:"url"`    // of To
	Reason string `json:"reason"` // failover, failback, manual or edit; "" before v2.0.1
}

// InputFailedData is the data of [EventInputFailed].
type InputFailedData struct {
	Input  int    `json:"input"`
	URL    string `json:"url"`
	Error  string `json:"error"`
	Active bool   `json:"active"` // it was the active input
}

// TranscoderStartedData is the data of [EventTranscoderStarted].
type TranscoderStartedData struct {
	Child  string `json:"child"` // transcoder or thumbnailer
	PID    int    `json:"pid"`
	Spawns int64  `json:"spawns"`
}

// TranscoderExitedData is the data of [EventTranscoderExited].
type TranscoderExitedData struct {
	Child string `json:"child"` // transcoder or thumbnailer
	PID   int    `json:"pid"`   // 0 when it failed to start
	Error string `json:"error"`
}

// PushConnectedData is the data of [EventPushConnected].
type PushConnectedData struct {
	Push   string `json:"push"` // the push's ID, as the status shows it
	Target string `json:"target"`
}

// PushFailedData is the data of [EventPushFailed].
type PushFailedData struct {
	Push   string `json:"push"`
	Target string `json:"target"`
	Error  string `json:"error"`
}

// SessionStartedData is the data of [EventSessionStarted]. Its fields are those of a [Session].
type SessionStartedData struct {
	ID             string    `json:"id"`
	Direction      Direction `json:"direction"`
	Served         string    `json:"served"`
	Output         Output    `json:"output"`
	Remote         string    `json:"remote"`
	Country        string    `json:"country"`
	Secure         bool      `json:"secure"`
	Transport      string    `json:"transport"`
	SRTP           bool      `json:"srtp"`
	Inferred       bool      `json:"inferred"`
	Timeshift      bool      `json:"timeshift"`
	Authorized     bool      `json:"authorized"`
	TokenID        string    `json:"token_id"`
	TokenExpiresAt time.Time `json:"token_expires_at"`
	StartedAt      time.Time `json:"started_at"`
}

// SessionEndedData is the data of [EventSessionEnded].
type SessionEndedData struct {
	SessionStartedData
	Reason     string `json:"reason"` // such as left, kicked, token_expired or idle
	Bytes      int64  `json:"bytes"`
	DurationMS int64  `json:"duration_ms"`
}

// SessionRefusedData is the data of [EventSessionRefused].
type SessionRefusedData struct {
	Served    string `json:"served"`
	Output    Output `json:"output"`
	Remote    string `json:"remote"` // the IP alone
	Country   string `json:"country"`
	Timeshift bool   `json:"timeshift"`
	Reason    string `json:"reason"` // such as missing, expired or ip_denied
	Policy    string `json:"policy"` // the stream's playback policy
}

// WebhookTestData is the data of [EventWebhookTest].
type WebhookTestData struct {
	Target string `json:"target"`
}
