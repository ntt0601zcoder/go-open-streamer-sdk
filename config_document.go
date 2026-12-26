package openstreamer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"

	"go.yaml.in/yaml/v3"
)

// ErrNoConfigKey is matched by the error of a [ConfigDocument] for a path that the config does not hold.
var ErrNoConfigKey = errors.New("the config does not hold it")

// ConfigDocument is the config's YAML text, open for the edit of its parts. The comments and the order of
// everything else stay, as they do when the server itself edits the file; blank lines and the indentation
// may change.
//
// A path names a part by its keys, as the configuration reference of Open Streamer writes them, joined by
// dots. An entry of a list is named in brackets, by its name: users[ops].role, webhooks.targets[audit].keep,
// templates[news].outputs. A policy is named by its code, and a rendition by its label. A list whose entries
// have none of these, such as a stream's inputs, is read and set whole. An entry is never named by its place.
type ConfigDocument struct {
	text    []byte
	root    *yaml.Node // the document's mapping
	doc     *yaml.Node
	changed bool
}

// ParseConfig opens a config's text.
func ParseConfig(text []byte) (*ConfigDocument, error) {
	doc := new(yaml.Node)
	dec := yaml.NewDecoder(bytes.NewReader(text))
	if err := dec.Decode(doc); err != nil {
		return nil, fmt.Errorf("openstreamer: parse the config: %w", err)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, errors.New("openstreamer: parse the config: more follows the first document")
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("openstreamer: parse the config: it is not a mapping")
	}
	return &ConfigDocument{text: text, doc: doc, root: doc.Content[0]}, nil
}

// Text returns the config's text with the edits.
func (d *ConfigDocument) Text() ([]byte, error) {
	if !d.changed {
		return d.text, nil
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := errors.Join(enc.Encode(d.doc), enc.Close()); err != nil {
		return nil, fmt.Errorf("openstreamer: encode the config: %w", err)
	}
	return b.Bytes(), nil
}

// Get decodes the part at path into v, by v's json tags, so the types of this package fit. The error for a
// part that is not there, or is null, matches [ErrNoConfigKey]: the server's default is in force.
func (d *ConfigDocument) Get(path string, v any) error {
	steps, err := parsePath(path)
	if err != nil {
		return err
	}
	n := d.root
	for _, st := range steps {
		if _, n, err = st.find(n); err != nil {
			return pathError("read", path, err)
		}
		if n == nil || isNull(n) {
			return pathError("read", path, ErrNoConfigKey)
		}
	}
	b, err := toJSON(n)
	if err != nil {
		return pathError("read", path, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return pathError("read", path, err)
	}
	return nil
}

// Set writes v at path, encoded by its json tags, in place of the whole part that was there. Keys that are
// missing on the way are added. A path that ends in a list's entry replaces the entry of that name, or
// appends one. The way to any other key goes only through entries that exist, or the error matches
// [ErrNoConfigKey].
//
// When the part that was there holds a field that v's type has no place for, the error matches
// [ErrUnknownFields] and nothing changes: a newer server has rules that this SDK would drop. Set the keys you
// mean one by one then, or give a map.
func (d *ConfigDocument) Set(path string, v any) error {
	steps, err := parsePath(path)
	if err != nil {
		return err
	}
	value, err := toNode(v)
	if err != nil {
		return pathError("set", path, err)
	}
	// The steps are checked before the first key is added, so that a refused Set changes nothing.
	n := d.root
	for i, st := range steps {
		if _, n, err = st.find(n); err != nil {
			return pathError("set", path, err)
		}
		if n != nil {
			continue
		}
		for j := i; j < len(steps)-1; j++ {
			if steps[j].entry { // an entry of one key alone would be no use
				return pathError("set", path, ErrNoConfigKey)
			}
		}
		break
	}
	if n != nil && dropsFields(n, v) {
		return pathError("set", path, ErrUnknownFields)
	}
	last := steps[len(steps)-1]
	if last.entry {
		if value.Kind != yaml.MappingNode {
			return pathError("set", path, errors.New("the entry is not an object"))
		}
		switch _, id, _ := (step{name: last.idKey}).find(value); {
		case id == nil:
			value.Content = append([]*yaml.Node{scalar(last.idKey), scalar(last.name)}, value.Content...)
		case id.Kind == yaml.ScalarNode && id.ShortTag() == "!!str" && id.Value == "":
			id.Value = last.name // a struct whose Name was left out
		case id.Value != last.name:
			return pathError("set", path, fmt.Errorf("the entry's own %s is another one", last.idKey))
		}
		if n == nil && last.list == "push" && digitsRE.MatchString(last.name) {
			return pathError("set", path, errors.New("an entry is named by its name, not its place: set the list whole"))
		}
	}
	n = d.root
	for i, st := range steps {
		if n = st.make(n); i == len(steps)-1 {
			value.HeadComment, value.FootComment = n.HeadComment, n.FootComment
			if value.Kind == yaml.ScalarNode {
				value.LineComment = n.LineComment
			}
			*n = *value
		}
	}
	d.changed = true
	return nil
}

// Delete removes the part at path, a key or a list's entry, with its comments. The error for a part that is
// not there matches [ErrNoConfigKey].
func (d *ConfigDocument) Delete(path string) error {
	steps, err := parsePath(path)
	if err != nil {
		return err
	}
	n := d.root
	for i, st := range steps {
		at, child, err := st.find(n)
		if err != nil {
			return pathError("delete", path, err)
		}
		if child == nil {
			return pathError("delete", path, ErrNoConfigKey)
		}
		if i < len(steps)-1 {
			n = child
			continue
		}
		width := 2 // a key and its value
		if st.entry {
			width = 1
		}
		n.Content = append(n.Content[:at], n.Content[at+width:]...)
		if len(n.Content) == 0 {
			n.Style = yaml.FlowStyle // [] or {}
		}
	}
	d.changed = true
	return nil
}

func pathError(op, path string, err error) error {
	return fmt.Errorf("openstreamer: %s %s in the config: %w", op, path, err)
}

// step is one step of a path: a key of a mapping, or an entry of a list.
type step struct {
	name  string
	entry bool
	idKey string // of an entry: the key that names it
	list  string // of an entry: the key of its list
}

// entryKeys are the lists whose entries have a name, and the key that holds it.
var entryKeys = map[string]string{
	"users": "name", "vod": "name", "targets": "name", "templates": "name", "streams": "name", "push": "name",
	"policies": "code", "renditions": "label",
}

var digitsRE = regexp.MustCompile(`^[0-9]+$`)

var stepRE = regexp.MustCompile(`^([a-z][a-z0-9_]*)(?:\[([^\[\]]+)\])?(\.|$)`)

func parsePath(path string) ([]step, error) {
	var steps []step
	for rest := path; rest != "" || steps == nil; {
		m := stepRE.FindStringSubmatch(rest)
		if m == nil || (m[3] == "." && len(rest) == len(m[0])) {
			return nil, fmt.Errorf("openstreamer: %q is no path of the config: want keys joined by dots, such as webhooks.targets[ops].url", path)
		}
		steps = append(steps, step{name: m[1]})
		if m[2] != "" {
			id, ok := entryKeys[m[1]]
			if !ok {
				return nil, fmt.Errorf("openstreamer: %q is no path of the config: the entries of %s have no names, so read and set the list whole", path, m[1])
			}
			steps = append(steps, step{name: m[2], entry: true, idKey: id, list: m[1]})
		}
		rest = rest[len(m[0]):]
	}
	return steps, nil
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" }

// find returns the child of n that the step names and its place in n.Content, or nil when n has none.
func (s step) find(n *yaml.Node) (int, *yaml.Node, error) {
	if isNull(n) {
		return 0, nil, nil
	}
	if s.entry {
		if n.Kind != yaml.SequenceNode {
			return 0, nil, fmt.Errorf("there is no list to find [%s] in", s.name)
		}
		for i, e := range n.Content {
			if e.Kind != yaml.MappingNode {
				return 0, nil, fmt.Errorf("the list holds plain values, and no entry [%s]", s.name)
			}
			if _, id, _ := (step{name: s.idKey}).find(e); id != nil && id.Kind == yaml.ScalarNode && id.Value == s.name {
				return i, e, nil
			}
		}
		return 0, nil, nil
	}
	if n.Kind != yaml.MappingNode {
		return 0, nil, fmt.Errorf("%s is under a value that has no keys", s.name)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == s.name {
			return i, n.Content[i+1], nil
		}
	}
	return 0, nil, nil
}

// make returns the child of n that the step names, and adds a null one when n has none.
func (s step) make(n *yaml.Node) *yaml.Node {
	if _, child, _ := s.find(n); child != nil {
		return child
	}
	if s.entry {
		n.Kind, n.Tag, n.Value = yaml.SequenceNode, "!!seq", ""
	} else {
		n.Kind, n.Tag, n.Value = yaml.MappingNode, "!!map", ""
	}
	n.Style = 0 // an empty [] or {} becomes a block
	child := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}
	if !s.entry {
		n.Content = append(n.Content, scalar(s.name))
	}
	n.Content = append(n.Content, child)
	return child
}

func scalar(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }

// toJSON encodes a part of the config, of the server's reading: what YAML takes for a date is a text.
func toJSON(n *yaml.Node) ([]byte, error) {
	var value any
	if err := textDates(n).Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

// textDates returns a copy of n whose dates are strings.
func textDates(n *yaml.Node) *yaml.Node {
	c := *n
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" {
		c.Tag = "!!str"
	}
	c.Content = make([]*yaml.Node, len(n.Content))
	for i, child := range n.Content {
		c.Content[i] = textDates(child)
	}
	return &c
}

// dropsFields reports whether n holds a field that v's type has no place for, so that v in its place would
// drop it. A part of another shape, which v cannot be an edit of, is no such part.
func dropsFields(n *yaml.Node, v any) bool {
	b, err := toJSON(n)
	if err != nil {
		return false
	}
	typ := reflect.TypeOf(v)
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	old := reflect.New(typ)
	if json.Unmarshal(b, old.Interface()) != nil {
		return false
	}
	// Stream and Policy decode themselves, which hides their fields from the check of the whole.
	switch o := old.Interface().(type) {
	case *Stream:
		return o.unknown
	case *Policy:
		return o.unknown
	case *[]Stream:
		return slices.ContainsFunc(*o, func(s Stream) bool { return s.unknown })
	case *[]Policy:
		return slices.ContainsFunc(*o, func(p Policy) bool { return p.unknown })
	}
	return hasUnknownFields(b, reflect.New(typ).Interface())
}

// toNode encodes v by its json tags: JSON is YAML too.
func toNode(v any) (*yaml.Node, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	n := doc.Content[0]
	if isNull(n) {
		return nil, errors.New("the value is null: use Delete")
	}
	plain(n)
	return n, nil
}

// plain drops JSON's quotes and braces, for the encoder to choose its own. An empty list or object keeps
// its brackets.
func plain(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode || len(n.Content) > 0 {
		n.Style = 0
	}
	for _, c := range n.Content {
		plain(c)
	}
}
