package openstreamer_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	openstreamer "github.com/ntt0601zcoder/go-open-streamer-sdk"
	"github.com/ntt0601zcoder/go-open-streamer-sdk/token"
	"github.com/ntt0601zcoder/go-open-streamer-sdk/webhook"
)

func Example() {
	ctx := context.Background()
	c, err := openstreamer.New("http://127.0.0.1:8081", openstreamer.WithBasicAuth("ops", os.Getenv("OPS_PASSWORD")))
	if err != nil {
		log.Fatal(err)
	}
	res, err := c.Streams.Put(ctx, &openstreamer.Stream{
		Name:    "cam1",
		Inputs:  []openstreamer.Input{{URL: "rtsp://camera.example.net/stream1"}},
		Outputs: &openstreamer.Outputs{HLS: true, DASH: true},
	})
	var refused *openstreamer.Error
	if errors.As(err, &refused) {
		log.Fatalf("%s: %q", refused.Code, refused.Errors)
	}
	if err != nil {
		log.Fatal(err)
	}
	log.Println(res.Applied)
}

func ExampleStreamsService_update() {
	ctx := context.Background()
	c, err := openstreamer.New("http://127.0.0.1:8081", openstreamer.WithBasicAuth("ops", os.Getenv("OPS_PASSWORD")))
	if err != nil {
		log.Fatal(err)
	}
	// Everything but the title stays, the camera's masked password included.
	_, err = c.Streams.Update(ctx, "cam1", func(st *openstreamer.Stream) error {
		st.Title = "Front gate"
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
}

func ExampleConfigDocument() {
	cfg, err := openstreamer.ParseConfig([]byte(`version: 1
sessions:
  idle_timeout_sec: 30 # seconds
users:
  - name: ops
    role: editor
`))
	if err != nil {
		log.Fatal(err)
	}
	err = errors.Join(
		cfg.Set("sessions.idle_timeout_sec", 60),
		cfg.Set("users[ops].streams", []string{"cam1"}),
	)
	if err != nil {
		log.Fatal(err)
	}
	text, err := cfg.Text()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(string(text))
	// Output:
	// version: 1
	// sessions:
	//   idle_timeout_sec: 60 # seconds
	// users:
	//   - name: ops
	//     role: editor
	//     streams:
	//       - cam1
}

func ExampleEventsService() {
	ctx := context.Background()
	c, err := openstreamer.New("http://127.0.0.1:8081", openstreamer.WithBasicAuth("ops", os.Getenv("OPS_PASSWORD")))
	if err != nil {
		log.Fatal(err)
	}
	for ev, err := range c.Events.Subscribe(ctx, "stream.*", "input.*") {
		if err != nil {
			log.Fatal(err)
		}
		switch ev.Type { //nolint:exhaustive // the others do not matter here
		case openstreamer.EventReset:
			log.Println("events may be missing: read the statuses again")
		case openstreamer.EventInputSwitched:
			var d openstreamer.InputSwitchedData
			if err := ev.DecodeData(&d); err != nil {
				log.Fatal(err)
			}
			log.Printf("%s: input %d to %d: %s", ev.Stream, d.From, d.To, d.Reason)
		}
	}
}

// auditedStreams changes one method of a service and leaves the others.
type auditedStreams struct{ openstreamer.StreamsService }

func (a auditedStreams) Delete(ctx context.Context, name string, opts ...openstreamer.WriteOption) error {
	log.Println("delete", name)
	return a.StreamsService.Delete(ctx, name, opts...)
}

func ExampleClient_override() {
	c, err := openstreamer.New("http://127.0.0.1:8081")
	if err != nil {
		log.Fatal(err)
	}
	c.Streams = auditedStreams{c.Streams}
}

func Example_playToken() {
	text, err := token.Sign([]byte(os.Getenv("TOKEN_SECRET")), token.Claims{
		Action:  token.Play,
		Stream:  "cam1",
		Expires: token.ExpiresAfter(time.Now(), 4*time.Hour),
		ID:      "viewer-7",
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Println("http://media.example.net:8080/live/cam1/hls/index.m3u8?token=" + text)
}

func Example_webhook() {
	h, err := webhook.NewHandler(func(_ context.Context, events []openstreamer.Event) error {
		for _, ev := range events {
			log.Println(ev.ID, ev.Type, ev.Stream)
		}
		return nil // an error makes the server send them again
	}, os.Getenv("HOOK_SECRET"))
	if err != nil {
		log.Fatal(err)
	}
	http.Handle("/openstreamer", h)
}
