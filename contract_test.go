package openstreamer

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// These tests hold the SDK to testdata/openapi.json and testdata/events.md, which are copies of the files
// of Open Streamer ServerVersion. A field, a route, a code or an event that one side lacks fails them.

type schema struct {
	Ref        string             `json:"$ref"`
	Type       any                `json:"type"` // a string, or a list with "null"
	Format     string             `json:"format"`
	Enum       []string           `json:"enum"`
	Properties map[string]*schema `json:"properties"`
	Additional json.RawMessage    `json:"additionalProperties"`
	Items      *schema            `json:"items"`
	AllOf      []*schema          `json:"allOf"`
	OneOf      []*schema          `json:"oneOf"`
}

type operation struct {
	ID        string `json:"operationId"`
	Responses map[string]struct {
		Content map[string]struct {
			Schema *schema `json:"schema"`
		} `json:"content"`
	} `json:"responses"`
	RequestBody struct {
		Content map[string]struct {
			Schema *schema `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
}

type document struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas map[string]*schema `json:"schemas"`
	} `json:"components"`
}

func loadDocument(t *testing.T) document {
	t.Helper()
	b, err := os.ReadFile("testdata/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var d document
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// operations returns the document's operations by "METHOD path".
func (d document) operations(t *testing.T) map[string]operation {
	t.Helper()
	ops := map[string]operation{}
	for path, item := range d.Paths {
		for method, raw := range item {
			if method == "parameters" {
				continue
			}
			var op operation
			if err := json.Unmarshal(raw, &op); err != nil {
				t.Fatalf("%s %s: %v", method, path, err)
			}
			ops[strings.ToUpper(method)+" "+path] = op
		}
	}
	return ops
}

// schemaTypes is the Go type of every schema of the document.
var schemaTypes = map[string]reflect.Type{
	"Template": reflect.TypeFor[Template](),
	"Stream":   reflect.TypeFor[Stream](), "RuntimeStream": reflect.TypeFor[RuntimeStream](),
	"Input": reflect.TypeFor[Input](), "Transcode": reflect.TypeFor[Transcode](),
	"TranscodeVideo": reflect.TypeFor[VideoOptions](), "Rendition": reflect.TypeFor[Rendition](),
	"Audio": reflect.TypeFor[Audio](), "Watermark": reflect.TypeFor[Watermark](),
	"Thumbnail": reflect.TypeFor[Thumbnail](), "DVR": reflect.TypeFor[DVR](), "Live": reflect.TypeFor[Live](),
	"Outputs": reflect.TypeFor[Outputs](), "Push": reflect.TypeFor[Push](),
	"Status": reflect.TypeFor[Status](), "StatusTrack": reflect.TypeFor[StatusTrack](),
	"StatusTranscoder": reflect.TypeFor[StatusTranscoder](), "StatusPush": reflect.TypeFor[StatusPush](),
	"StatusInput": reflect.TypeFor[StatusInput](), "StatusInputError": reflect.TypeFor[StatusInputError](),
	"StatusPacketLoss": reflect.TypeFor[StatusPacketLoss](), "StatusRendition": reflect.TypeFor[StatusRendition](),
	"Activation": reflect.TypeFor[Activation](), "Outcome": reflect.TypeFor[Outcome](),
	"PutStreamResult": reflect.TypeFor[PutStreamResult](), "ApplyResult": reflect.TypeFor[ApplyResult](),
	"ConfigStatus": reflect.TypeFor[ConfigStatus](), "CertStatus": reflect.TypeFor[CertStatus](),
	"Asset": reflect.TypeFor[Asset](), "AssetPut": reflect.TypeFor[PutAssetResult](),
	"VODMount": reflect.TypeFor[VODMount](), "VODEntry": reflect.TypeFor[VODEntry](),
	"VODListing": reflect.TypeFor[VODListing](), "WebhooksStatus": reflect.TypeFor[WebhooksStatus](),
	"WebhookTargetStatus": reflect.TypeFor[WebhookTargetStatus](), "EventStats": reflect.TypeFor[EventStats](),
	"Session": reflect.TypeFor[Session](), "SessionList": reflect.TypeFor[SessionList](),
	"Token": reflect.TypeFor[Token](), "Policy": reflect.TypeFor[Policy](),
	"PutPolicyResult": reflect.TypeFor[PutPolicyResult](), "PolicyStatus": reflect.TypeFor[PolicyStatus](),
	"DVRInfo": reflect.TypeFor[DVRInfo](), "DVRRange": reflect.TypeFor[DVRRange](),
	"DVRGap": reflect.TypeFor[DVRGap](), "DVRDropped": reflect.TypeFor[DVRDropped](),
	"Me": reflect.TypeFor[Me](), "SignedIn": reflect.TypeFor[SignedIn](), "Endpoints": reflect.TypeFor[Endpoints](),
}

// untyped are the schemas without a Go type, with why.
var untyped = map[string]string{
	"StatusList":  "Statuses returns its one list",
	"PolicyList":  "Policies.List returns its one list",
	"Error":       "read by responseError",
	"ErrorDetail": "read by responseError; its codes are checked by TestErrorCodes",
}

// enums are the constants of every type of the SDK that has some.
var enums = map[reflect.Type][]string{
	reflect.TypeFor[Applied](): {
		string(AppliedCreated), string(AppliedStarted), string(AppliedStopped), string(AppliedUnchanged),
		string(AppliedMetadata), string(AppliedOutputs), string(AppliedLive), string(AppliedRebuild), string(AppliedDeleted),
	},
	reflect.TypeFor[StreamState](): {
		string(StreamStopped), string(StreamStarting), string(StreamRunning), string(StreamNoInput), string(StreamBackoff),
	},
	reflect.TypeFor[InputState](): {
		string(InputActive), string(InputStandby), string(InputOpening), string(InputBackoff), string(InputIdle),
	},
	reflect.TypeFor[Output](): {
		string(OutputHLS), string(OutputDASH), string(OutputHTTPTS), string(OutputRTMP), string(OutputRTSP), string(OutputSRT),
	},
	reflect.TypeFor[Direction]():     {string(DirectionPlay), string(DirectionPublish)},
	reflect.TypeFor[Role]():          {string(RoleViewer), string(RoleEditor), string(RoleToken)},
	reflect.TypeFor[PolicyApplied](): {string(PolicyCreated), string(PolicyUpdated), string(PolicyUnchanged)},
	reflect.TypeFor[TokenAction]():   {string(ActionPlay), string(ActionPublish)},
}

func TestSchemas(t *testing.T) {
	d := loadDocument(t)
	for name, s := range d.Components.Schemas {
		typ, ok := schemaTypes[name]
		if !ok {
			if untyped[name] == "" {
				t.Errorf("schema %s has no Go type", name)
			}
			continue
		}
		compareObject(t, name, s, typ)
	}
	for name := range schemaTypes {
		if d.Components.Schemas[name] == nil {
			t.Errorf("schema %s is not in the document", name)
		}
	}
	for op, o := range d.operations(t) {
		if o.ID == "mintToken" {
			compareObject(t, op, o.RequestBody.Content["application/json"].Schema, reflect.TypeFor[TokenRequest]())
		}
	}
}

func fields(typ reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range typ.NumField() {
		f := typ.Field(i)
		if f.Anonymous {
			maps.Copy(out, fields(f.Type))
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.IsExported() && name != "-" {
			out[name] = f.Type
		}
	}
	return out
}

func compareObject(t *testing.T, at string, s *schema, typ reflect.Type) {
	t.Helper()
	got := fields(typ)
	for name, p := range s.Properties {
		if got[name] == nil {
			t.Errorf("%s.%s: %s has no such field", at, name, typ)
			continue
		}
		compare(t, at+"."+name, p, got[name])
	}
	for name := range got {
		if s.Properties[name] == nil {
			t.Errorf("%s: %s has a field %q the document lacks", at, typ, name)
		}
	}
}

func compare(t *testing.T, at string, s *schema, typ reflect.Type) {
	t.Helper()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if len(s.AllOf) == 1 {
		s = s.AllOf[0]
	}
	if s.Ref != "" {
		name := s.Ref[strings.LastIndex(s.Ref, "/")+1:]
		if schemaTypes[name] != typ {
			t.Errorf("%s: is a %s, not a %s", at, typ, name)
		}
		return
	}
	if want, ok := enums[typ]; ok {
		got := slices.DeleteFunc(slices.Clone(s.Enum), func(v string) bool { return v == "" })
		if !sameSet(got, want) {
			t.Errorf("%s: the document has %q, and %s %q", at, got, typ, want)
		}
	}
	if len(s.OneOf) > 0 {
		if typ != reflect.TypeFor[DVRRenditions]() {
			t.Errorf("%s: a oneOf without a type of its own", at)
		}
		return
	}
	kind, _ := s.Type.(string)
	if list, ok := s.Type.([]any); ok {
		kind, _ = list[0].(string)
	}
	ok := false
	switch kind {
	case "string":
		ok = typ.Kind() == reflect.String
		if s.Format == "date-time" {
			ok = typ == reflect.TypeFor[time.Time]()
		}
	case "integer":
		ok = typ.Kind() == reflect.Int || typ.Kind() == reflect.Int64
	case "number":
		ok = typ.Kind() == reflect.Float64
	case "boolean":
		ok = typ.Kind() == reflect.Bool
	case "array":
		if ok = typ.Kind() == reflect.Slice; ok {
			compare(t, at+"[]", s.Items, typ.Elem())
		}
	case "object":
		switch typ.Kind() { //nolint:exhaustive // an object is one of the two
		case reflect.Struct:
			ok = true
			compareObject(t, at, s, typ)
		case reflect.Map:
			ok = true
			var value schema
			if len(s.Additional) > 0 && json.Unmarshal(s.Additional, &value) == nil && value.Type != nil {
				compare(t, at+"{}", &value, typ.Elem())
			}
		}
	}
	if !ok {
		t.Errorf("%s: a %v (%s) in the document is a %s", at, s.Type, s.Format, typ)
	}
}

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(a))), slices.Compact(slices.Sorted(slices.Values(b))))
}

// constants returns the values of the constants of one type in a source file.
func constants(t *testing.T, file, typ string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range regexp.MustCompile(`(?m)^\s+\w+\s+`+typ+`\s+= "([^"]+)"`).FindAllStringSubmatch(string(b), -1) {
		out = append(out, m[1])
	}
	return out
}

func TestErrorCodes(t *testing.T) {
	want := loadDocument(t).Components.Schemas["ErrorDetail"].Properties["code"].Enum
	if got := constants(t, "errors.go", "ErrorCode"); !sameSet(got, want) {
		t.Errorf("the SDK has %q, and the document %q", got, want)
	}
}

// eventData is the Go type of every event's data; nil is an event without any.
var eventData = map[EventType]any{
	EventServerStarted: ServerStartedData{}, EventServerStopping: nil,
	EventConfigApplied: ConfigAppliedData{}, EventConfigReloadFailed: FailureData{},
	EventTLSReloaded: TLSReloadedData{}, EventTLSReloadFailed: FailureData{},
	EventStreamCreated: StreamCreatedData{}, EventStreamUpdated: StreamUpdatedData{}, EventStreamDeleted: StreamDeletedData{},
	EventStreamStarted: nil, EventStreamStopped: nil, EventStreamFailed: StreamFailedData{}, EventStreamRestarted: ReasonData{},
	EventInputActive: InputActiveData{}, EventInputSwitched: InputSwitchedData{}, EventInputFailed: InputFailedData{},
	EventTranscoderStarted: TranscoderStartedData{}, EventTranscoderExited: TranscoderExitedData{},
	EventPushConnected: PushConnectedData{}, EventPushFailed: PushFailedData{},
	EventSessionStarted: SessionStartedData{}, EventSessionEnded: SessionEndedData{}, EventSessionRefused: SessionRefusedData{},
	EventRecordingStarted: nil, EventRecordingStopped: ReasonData{}, EventRecordingDropped: ReasonData{},
	EventWebhookTest: WebhookTestData{},
}

func TestEventTypes(t *testing.T) {
	b, err := os.ReadFile("testdata/events.md")
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	quoted := regexp.MustCompile("`([a-z_]+)`")
	for _, row := range regexp.MustCompile("(?m)^\\| `([a-z_.]+)` \\| (?:Yes|No) \\|([^|]*)\\|").FindAllStringSubmatch(string(b), -1) {
		types = append(types, row[1])
		var want, got []string
		for _, m := range quoted.FindAllStringSubmatch(row[2], -1) {
			want = append(want, m[1])
		}
		data, ok := eventData[EventType(row[1])]
		if !ok {
			t.Errorf("%s has no data type in this test", row[1])
			continue
		}
		if data != nil {
			got = slices.Collect(maps.Keys(fields(reflect.TypeOf(data))))
		}
		if !sameSet(got, want) {
			t.Errorf("%s: the SDK's data has %q, and the server's %q", row[1], got, want)
		}
	}
	got := slices.DeleteFunc(constants(t, "event_types.go", "EventType"), func(s string) bool { return s == string(EventReset) })
	if len(types) < 20 || !sameSet(got, types) {
		t.Errorf("the SDK has %q, and the server %q", got, types)
	}
}

// TestRoutes calls every method of the SDK and holds the requests to the document's routes: none is
// missing, and none is made up.
func TestRoutes(t *testing.T) {
	ops := loadDocument(t).operations(t)
	type route struct {
		key     string
		pattern *regexp.Regexp
	}
	var routes []route
	for key := range ops {
		p := regexp.MustCompile(`\\\{path\\\}`).ReplaceAllString(regexp.QuoteMeta(key), `.+`)
		p = regexp.MustCompile(`\\\{[a-z]+\\\}`).ReplaceAllString(p, `[^/]+`)
		routes = append(routes, route{key, regexp.MustCompile("^" + p + "$")})
	}
	seen := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := r.Method + " " + r.URL.Path
		var key string
		for _, rt := range routes {
			if rt.pattern.MatchString(req) && (key == "" || !strings.Contains(rt.key, "{")) {
				key = rt.key
			}
		}
		if key == "" {
			t.Errorf("%s is no route of the document", req)
			return
		}
		seen[key] = true
		if user, pass, ok := r.BasicAuth(); !ok || user != "ops" || pass != "secret" {
			t.Errorf("%s: no credentials", req)
		}
		if (r.Method != http.MethodGet) != (r.Header.Get("X-Requested-By") != "") {
			t.Errorf("%s: X-Requested-By is %q", req, r.Header.Get("X-Requested-By"))
		}
		body := ops[key].RequestBody.Content
		if ct := r.Header.Get("Content-Type"); len(body) > 0 && body[ct].Schema == nil {
			t.Errorf("%s: Content-Type %q, want one of %q", req, ct, slices.Collect(maps.Keys(body)))
		}
		switch {
		case key == "GET /api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "id: a-1\nevent: stream.started\ndata: {\"id\":\"a-1\",\"type\":\"stream.started\",\"data\":{}}\n\n")
		case ops[key].Responses["204"].Content != nil || strings.HasPrefix(key, "DELETE") || key == "POST /api/v1/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			fmt.Fprint(w, "{}")
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL, WithBasicAuth("ops", "secret"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i, err := range everyCall(ctx, c) {
		if err != nil {
			t.Errorf("call %d: %v", i, err)
		}
	}
	for key := range ops {
		if !seen[key] {
			t.Errorf("no method calls %s", key)
		}
	}
}

func errOf[T any](_ T, err error) error          { return err }
func errOf2[A, B any](_ A, _ B, err error) error { return err }

func everyCall(ctx context.Context, c *Client) []error {
	var feed error
	for _, err := range c.Events.Subscribe(ctx) {
		feed = err
		break
	}
	return []error{
		c.System.Health(ctx), errOf(c.System.Version(ctx)), errOf(c.System.Me(ctx)), errOf(c.System.SignIn(ctx)), c.System.SignOut(ctx),
		errOf(c.System.Metrics(ctx)), errOf(c.System.OpenAPI(ctx)), feed,

		errOf(c.Streams.List(ctx)), errOf2(c.Streams.Get(ctx, "cam1")), errOf(c.Streams.Put(ctx, &Stream{Name: "cam1"})),
		c.Streams.Delete(ctx, "cam1"), errOf(c.Streams.Resolved(ctx, "cam1")), errOf(c.Streams.Status(ctx, "cam1")),
		errOf(c.Streams.Statuses(ctx)), errOf(c.Streams.Restart(ctx, "cam1")), errOf(c.Streams.ActivateInput(ctx, "cam1", 1)),
		errOf(c.Streams.DVR(ctx, "cam1", nil)), errOf(c.Streams.Thumbnail(ctx, "cam1")),
		errOf(c.Streams.MintToken(ctx, "cam1", TokenRequest{})),

		errOf2(c.Config.Get(ctx)), errOf(c.Config.Put(ctx, []byte("version: 1"), `"t"`)), errOf(c.Config.Reload(ctx)),
		errOf(c.Config.Status(ctx)),

		errOf(c.Sessions.List(ctx, nil)), errOf(c.Sessions.Get(ctx, "ab")), c.Sessions.Kick(ctx, "ab"),

		errOf(c.Policies.List(ctx)), errOf2(c.Policies.Get(ctx, "p")), errOf(c.Policies.Put(ctx, &Policy{Code: "p"})),
		c.Policies.Delete(ctx, "p"), errOf(c.Policies.Status(ctx, "p")),

		errOf(c.Assets.List(ctx)), errOf(c.Assets.Get(ctx, "a.png")),
		errOf(c.Assets.Put(ctx, "a.png", strings.NewReader("x"))), c.Assets.Delete(ctx, "a.png"),

		errOf(c.VOD.Mounts(ctx)), errOf(c.VOD.List(ctx, "vod", "")), errOf(c.VOD.Get(ctx, "vod", "a/b.ts")),
		errOf(c.VOD.Put(ctx, "vod", "a/b.ts", strings.NewReader("x"))), c.VOD.Delete(ctx, "vod", "a/b.ts"),

		errOf(c.Webhooks.Status(ctx)), errOf(c.Webhooks.Test(ctx, "ops")),
	}
}

// TestVersionsDocumented holds the tables of versions to version.go and to what CI runs.
func TestVersionsDocumented(t *testing.T) {
	minor := Version[:strings.LastIndex(Version, ".")] + ".x"
	for file, want := range map[string]string{
		"README.md":                fmt.Sprintf("| %s | Open Streamer **%s** | %s to %s |", minor, ServerVersion, MinServerVersion, ServerVersion),
		"CHANGELOG.md":             fmt.Sprintf("\nMade for Open Streamer %s. Works with %s to %s.\n", ServerVersion, MinServerVersion, ServerVersion),
		".github/workflows/ci.yml": "server: [" + MinServerVersion + ", ",
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %q", file, want)
		}
		if !strings.Contains(string(b), ServerVersion) {
			t.Errorf("%s does not name %s", file, ServerVersion)
		}
	}
	b, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\n## "+Version+"\n") {
		t.Errorf("CHANGELOG.md has no %s", Version)
	}
}
