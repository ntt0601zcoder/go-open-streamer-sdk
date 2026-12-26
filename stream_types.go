package openstreamer

import (
	"encoding/json"
	"errors"
	"time"
)

// Stream is one stream's document, as the server's config holds it. A field left out comes from the
// stream's template, when it has one. The configuration reference of Open Streamer lists the limits of
// every field, and the server checks them.
type Stream struct {
	// Name is the stream's key: 1 to 63 of a-z, 0-9 and -, not starting with -.
	Name        string   `json:"name"`
	Title       string   `json:"title,omitempty"`       // for people; needs v2.0.1
	Description string   `json:"description,omitempty"` // for people; needs v2.0.1
	Tags        []string `json:"tags,omitempty"`        // for people; needs v2.0.1

	Disabled       bool       `json:"disabled,omitempty"`        // kept in the config, and does not run
	Template       string     `json:"template,omitempty"`        // the template that fills what the stream leaves out
	Inputs         []Input    `json:"inputs,omitempty"`          // by priority, the first highest
	Layout         []string   `json:"layout,omitempty"`          // "video" and "audio"; empty means both
	AudioLanguage  *string    `json:"audio_language,omitempty"`  // a BCP 47 tag; "" declares none, whatever the template says
	Transcode      *Transcode `json:"transcode,omitempty"`       // nil passes the source through
	Thumbnail      *Thumbnail `json:"thumbnail,omitempty"`       // on with an IntervalSec above 0
	DVR            *DVR       `json:"dvr,omitempty"`             // on with a RetentionHours above 0
	Live           *Live      `json:"live,omitempty"`            // needs v2.0.1
	Outputs        *Outputs   `json:"outputs,omitempty"`         // nil turns every output off, unless the template has some
	PlaybackPolicy *string    `json:"playback_policy,omitempty"` // a policy's code; "" is none, whatever the template says; needs v2.0.1

	unknown bool // it was decoded from a document with a field this type lacks
}

// UnmarshalJSON decodes a document, and remembers whether it held a field this type lacks, which a Put
// then refuses to drop.
func (s *Stream) UnmarshalJSON(b []byte) error {
	type plain Stream
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*s = Stream(p)
	s.unknown = hasUnknownFields(b, new(plain))
	return nil
}

// Input is one source of a stream.
type Input struct {
	// URL is the source: rtmp, rtmps, rtsp, rtsps, srt, udp, http or https, copy://, publish:// for a
	// publisher, or <mount>://<path> for a file of the VOD library. Its secrets read as [Mask].
	URL        string            `json:"url"`
	Program    int               `json:"program,omitempty"`     // of a multi-program MPEG-TS; 0 is the first
	PIDs       []int             `json:"pids,omitempty"`        // of an MPEG-TS; empty keeps every one
	Headers    map[string]string `json:"headers,omitempty"`     // of an http or https input; the values read as [Mask]
	TimeoutSec int               `json:"timeout_sec,omitempty"` // to deliver the first frame; 0 is the default
}

// Transcode is a stream's ladder.
type Transcode struct {
	// Renditions are the rungs, each served as <stream>_<label>. Nil leaves them to the template, and an
	// empty slice that is not nil is no ladder.
	Renditions []Rendition   `json:"renditions,omitempty"`
	Audio      *Audio        `json:"audio,omitempty"`
	Watermark  *Watermark    `json:"watermark,omitempty"`
	Video      *VideoOptions `json:"video,omitempty"` // needs v2.0.1
}

// MarshalJSON keeps an empty Renditions, which means another thing than an absent one.
func (t Transcode) MarshalJSON() ([]byte, error) {
	out := struct {
		Renditions *[]Rendition  `json:"renditions,omitempty"`
		Audio      *Audio        `json:"audio,omitempty"`
		Watermark  *Watermark    `json:"watermark,omitempty"`
		Video      *VideoOptions `json:"video,omitempty"`
	}{nil, t.Audio, t.Watermark, t.Video}
	if t.Renditions != nil {
		out.Renditions = &t.Renditions
	}
	return json.Marshal(out)
}

// Rendition is one rung of a ladder: a copy of the source, or an encode.
type Rendition struct {
	Label          string `json:"label"`
	Copy           bool   `json:"copy,omitempty"`        // the source as it is; it takes nothing else but a label
	Codec          string `json:"codec,omitempty"`       // h264 (the default), h265 or av1; needs v2.0.1
	Width          int    `json:"width,omitempty"`       // 0 follows the height; needs v2.0.1
	Height         int    `json:"height,omitempty"`      // 0 follows the width
	ResizeMode     string `json:"resize_mode,omitempty"` // pad (the default), crop, stretch or fit; needs v2.0.1
	Framerate      string `json:"framerate,omitempty"`   // such as 25, 29.97 or 30000/1001; "" is the source's; needs v2.0.1
	BitrateKbps    int    `json:"bitrate_kbps,omitempty"`
	MaxBitrateKbps int    `json:"max_bitrate_kbps,omitempty"` // 0 is BitrateKbps
	BFrames        *int   `json:"b_frames,omitempty"`         // nil is the default, 0 none
	Preset         string `json:"preset,omitempty"`
	Encoder        string `json:"encoder,omitempty"`     // x264, x265, svtav1 or nvenc; "" is the codec's software encoder
	Profile        string `json:"profile,omitempty"`     // needs v2.0.1
	Level          string `json:"level,omitempty"`       // needs v2.0.1
	NoFallback     bool   `json:"no_fallback,omitempty"` // fail rather than encode in software when NVENC cannot be opened
}

// VideoOptions are settings of every encoded rung.
type VideoOptions struct {
	Deinterlace         string `json:"deinterlace,omitempty"`           // auto, tff, bff or progressive; "" is off
	KeyframeIntervalSec int    `json:"keyframe_interval_sec,omitempty"` // 0 is a keyframe at each of the source's
}

// Audio is the audio of every rung.
type Audio struct {
	Copy        bool    `json:"copy,omitempty"` // the source's audio as it is
	BitrateKbps int     `json:"bitrate_kbps,omitempty"`
	SampleRate  int     `json:"sample_rate,omitempty"`
	Channels    int     `json:"channels,omitempty"`
	GainDB      float64 `json:"gain_db,omitempty"` // in steps of 0.1; needs v2.0.1
}

// Watermark is a text or an image, one of the two, drawn on every encoded rung.
type Watermark struct {
	Text       string   `json:"text,omitempty"`
	Image      string   `json:"image,omitempty"`    // an asset's name
	Position   string   `json:"position,omitempty"` // tl (the default), tr, bl, br or c
	OpacityPct int      `json:"opacity_pct,omitempty"`
	SizePct    int      `json:"size_pct,omitempty"`     // of the picture's height
	TimeZone   string   `json:"time_zone,omitempty"`    // of a clock in the text
	MarginXPct *float64 `json:"margin_x_pct,omitempty"` // of the picture's width; needs v2.0.1
	MarginYPct *float64 `json:"margin_y_pct,omitempty"` // of the picture's height; needs v2.0.1
	Font       string   `json:"font,omitempty"`         // an asset's name; "" is the built-in font
}

// Thumbnail is the operator's preview of the source.
type Thumbnail struct {
	IntervalSec int `json:"interval_sec,omitempty"` // 0 turns it off
	Height      int `json:"height,omitempty"`
	Quality     int `json:"quality,omitempty"`
}

// DVR is a stream's recording.
type DVR struct {
	RetentionHours int            `json:"retention_hours,omitempty"` // 0 turns it off
	MaxSizeMB      int            `json:"max_size_mb,omitempty"`     // 0 is no cap
	Renditions     *DVRRenditions `json:"renditions,omitempty"`      // nil is every rung; needs v2.0.1
}

// The values of [DVRRenditions]'s Mode.
const (
	RecordAll   = "all"
	RecordFirst = "first"
)

// DVRRenditions says which rungs are recorded: a Mode, or the rungs of Labels when it is not nil.
type DVRRenditions struct {
	Mode   string
	Labels []string
}

// MarshalJSON encodes the word or the list.
func (r DVRRenditions) MarshalJSON() ([]byte, error) {
	if r.Labels != nil {
		return json.Marshal(r.Labels)
	}
	return json.Marshal(r.Mode)
}

// UnmarshalJSON decodes the word or the list.
func (r *DVRRenditions) UnmarshalJSON(b []byte) error {
	var labels []string
	if json.Unmarshal(b, &labels) == nil && labels != nil {
		*r = DVRRenditions{Labels: labels}
		return nil
	}
	var mode string
	if json.Unmarshal(b, &mode) == nil && mode != "" {
		*r = DVRRenditions{Mode: mode}
		return nil
	}
	return errors.New("openstreamer: dvr.renditions is neither a word nor a list of labels")
}

// Live is the segments of a stream's HLS and DASH.
type Live struct {
	SegmentSec     int `json:"segment_sec,omitempty"`     // 0 is the default, 2
	WindowSegments int `json:"window_segments,omitempty"` // 0 is the default, 6
}

// Outputs are the outputs a stream is served on, and where it is pushed.
type Outputs struct {
	HLS           bool   `json:"hls,omitempty"`
	DASH          bool   `json:"dash,omitempty"`
	HTTPTS        bool   `json:"httpts,omitempty"`
	RTMP          bool   `json:"rtmp,omitempty"`
	RTSP          bool   `json:"rtsp,omitempty"`
	SRT           bool   `json:"srt,omitempty"`
	SRTPassphrase string `json:"srt_passphrase,omitempty"` // reads as [Mask]
	PlayAuth      bool   `json:"play_auth,omitempty"`      // every output needs a play token
	Push          []Push `json:"push,omitempty"`
}

// Push is one target a stream is pushed to.
type Push struct {
	URL      string `json:"url"`                // its secrets read as [Mask]
	Name     string `json:"name,omitempty"`     // for people; needs v2.0.1
	Disabled bool   `json:"disabled,omitempty"` // needs v2.0.1
}

// Ptr returns a pointer to v, for the fields where an absent value and a zero one differ.
func Ptr[T any](v T) *T { return &v }

// RuntimeStream is a stream that a publish made from a template. It is in no config.
type RuntimeStream struct {
	Name     string    `json:"name"`
	Template string    `json:"template"`
	Since    time.Time `json:"since"`
}

// Template is a template of the config: what the streams that name it leave out comes from it, and a publish
// to one of its prefixes makes a runtime stream of it. No route serves one alone, so read and write it with
// [ConfigDocument], at a path such as templates[news].
type Template struct {
	Name        string   `json:"name"`
	Prefixes    []string `json:"prefixes,omitempty"`     // the paths a publisher may use
	PublishAuth bool     `json:"publish_auth,omitempty"` // a publish to a prefix needs a publish token
	MaxStreams  int      `json:"max_streams,omitempty"`  // the most runtime streams at once

	// The rest is as in a [Stream].

	Inputs         []Input    `json:"inputs,omitempty"`
	Layout         []string   `json:"layout,omitempty"`
	AudioLanguage  *string    `json:"audio_language,omitempty"`
	Transcode      *Transcode `json:"transcode,omitempty"`
	Thumbnail      *Thumbnail `json:"thumbnail,omitempty"`
	DVR            *DVR       `json:"dvr,omitempty"`
	Live           *Live      `json:"live,omitempty"` // needs v2.0.1
	Outputs        *Outputs   `json:"outputs,omitempty"`
	PlaybackPolicy *string    `json:"playback_policy,omitempty"` // needs v2.0.1
}
