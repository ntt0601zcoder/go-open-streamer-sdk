package openstreamer

import "time"

// Output is a protocol that plays or publishes a stream.
type Output string

// The outputs. A publisher comes on RTMP, RTSP or SRT.
const (
	OutputHLS    Output = "hls"
	OutputDASH   Output = "dash"
	OutputHTTPTS Output = "httpts"
	OutputRTMP   Output = "rtmp"
	OutputRTSP   Output = "rtsp"
	OutputSRT    Output = "srt"
)

// StreamState is the state of a stream.
type StreamState string

// The states of a stream.
const (
	StreamStopped  StreamState = "stopped"
	StreamStarting StreamState = "starting"
	StreamRunning  StreamState = "running"
	StreamNoInput  StreamState = "no_input"
	StreamBackoff  StreamState = "backoff"
)

// InputState is the state of an input.
type InputState string

// The states of an input.
const (
	InputActive  InputState = "active"  // it feeds the stream
	InputStandby InputState = "standby" // open and delivering, not feeding
	InputOpening InputState = "opening"
	InputBackoff InputState = "backoff"
	InputIdle    InputState = "idle"
)

// Status is a stream's state. A time that is zero is absent. The fields that a server of v2.0.0 does not
// send are at their zero value.
type Status struct {
	Name          string            `json:"name"`
	Title         string            `json:"title,omitempty"`
	Tags          []string          `json:"tags,omitempty"`
	State         StreamState       `json:"state"`
	Template      string            `json:"template,omitempty"`
	Runtime       bool              `json:"runtime,omitempty"` // a publish made it from a template
	Generation    int64             `json:"generation"`        // it grows with every rebuild
	Since         time.Time         `json:"since"`             // when the generation started; zero between generations
	Restarts      int64             `json:"restarts"`          // rebuilds after a failure
	Rebuilds      int64             `json:"rebuilds"`          // rebuilds for an edit
	LastError     string            `json:"last_error,omitempty"`
	LastErrorAt   time.Time         `json:"last_error_at"`
	Served        []string          `json:"served"` // the names the stream plays under
	Outputs       Outputs           `json:"outputs"`
	Sessions      map[Output]int64  `json:"sessions"` // the live play sessions of each output that is on
	Inputs        []string          `json:"inputs"`
	ActiveInput   int               `json:"active_input"` // -1 for none
	PinnedInput   int               `json:"pinned_input"` // -1 for none; needs v2.0.1, 0 before it
	InputSwitches int64             `json:"input_switches"`
	InputStats    []StatusInput     `json:"input_stats"`
	Tracks        []StatusTrack     `json:"tracks"`
	Transcoder    *StatusTranscoder `json:"transcoder,omitempty"`
	Pushes        []StatusPush      `json:"pushes,omitempty"`
	Renditions    []StatusRendition `json:"renditions,omitempty"`
}

// StatusTrack is one live track of the source or of a rendition.
type StatusTrack struct {
	Track       int     `json:"track"`
	Kind        string  `json:"kind"` // video or audio
	Codec       string  `json:"codec"`
	Codecs      string  `json:"codecs,omitempty"` // the RFC 6381 string
	BitrateKbps int64   `json:"bitrate_kbps"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	FPS         float64 `json:"fps,omitempty"` // 0 until measured
	Channels    int     `json:"channels,omitempty"`
	SampleRate  int     `json:"sample_rate,omitempty"`
}

// StatusTranscoder is the state of a stream's transcoder or thumbnailer.
type StatusTranscoder struct {
	PID              int   `json:"pid"` // 0 while none runs
	Spawns           int64 `json:"spawns"`
	Exits            int64 `json:"exits"`
	EncoderFallbacks int64 `json:"encoder_fallbacks"`
	BFramesCapped    int64 `json:"bframes_capped"`
	EncoderRefusals  int64 `json:"encoder_refusals"`
	Thumbnails       int64 `json:"thumbnails"`
}

// StatusPush is the state of one push.
type StatusPush struct {
	ID        string `json:"id"` // it changes when the server restarts
	Name      string `json:"name,omitempty"`
	Target    string `json:"target"`
	State     string `json:"state"`
	Connects  int64  `json:"connects"`
	Failures  int64  `json:"failures"`
	LastError string `json:"last_error,omitempty"`
}

// StatusInput is the state of one input.
type StatusInput struct {
	Index       int                `json:"index"`
	State       InputState         `json:"state"`
	BitrateKbps int64              `json:"bitrate_kbps"`
	Errors      []StatusInputError `json:"errors"` // the latest failures, oldest first
	PacketLoss  *StatusPacketLoss  `json:"packet_loss,omitempty"`
}

// StatusInputError is one failure of an input.
type StatusInputError struct {
	At      time.Time `json:"at"`
	Message string    `json:"message"`
}

// StatusPacketLoss counts the packets of an input's connection.
type StatusPacketLoss struct {
	Lost     int64 `json:"lost"`
	Received int64 `json:"received"`
}

// StatusRendition is one rung of the running ladder.
type StatusRendition struct {
	Name              string        `json:"name"` // the name it plays under
	Label             string        `json:"label"`
	TargetBitrateKbps int64         `json:"target_bitrate_kbps,omitempty"`
	BitrateKbps       int64         `json:"bitrate_kbps"`
	FPS               float64       `json:"fps,omitempty"` // 0 until measured
	Speed             *float64      `json:"speed"`         // media seconds per second; nil until known
	Restarts          int64         `json:"restarts"`
	Codecs            string        `json:"codecs,omitempty"`
	Tracks            []StatusTrack `json:"tracks"`
}

// DVRInfo is a stream's recording and its timeline.
type DVRInfo struct {
	Enabled        bool       `json:"enabled"`
	Attached       bool       `json:"attached"`  // a running stream feeds it
	Recording      bool       `json:"recording"` // media is arriving
	SizeBytes      int64      `json:"size_bytes"`
	RetentionHours int        `json:"retention_hours"`
	MaxSizeMB      int        `json:"max_size_mb"`
	Oldest         time.Time  `json:"oldest"` // zero without a range
	Newest         time.Time  `json:"newest"` // zero without a range
	Ranges         []DVRRange `json:"ranges"`
	Gaps           []DVRGap   `json:"gaps"`
	Truncated      bool       `json:"truncated"` // only the newest ranges are here
	Segments       int64      `json:"segments"`
	Dropped        DVRDropped `json:"dropped"`
	LastError      string     `json:"last_error,omitempty"`
	LastErrorAt    time.Time  `json:"last_error_at"`
}

// DVRRange is a recorded range.
type DVRRange struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// DVRGap is a hole between two recorded ranges.
type DVRGap struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// DVRDropped counts the segments a recording dropped, by reason.
type DVRDropped struct {
	Queue int64 `json:"queue"`
	Write int64 `json:"write"`
	Empty int64 `json:"empty"`
}
