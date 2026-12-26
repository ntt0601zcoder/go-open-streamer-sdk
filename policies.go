package openstreamer

import (
	"context"
	"encoding/json"
	"errors"
)

// PoliciesService reads and changes the playback policies. It needs Open Streamer v2.0.1.
type PoliciesService interface {
	// List returns the policies in force, by code.
	List(ctx context.Context) ([]Policy, error)

	// Get returns a policy and its tag for [IfMatch].
	Get(ctx context.Context, code string) (p *Policy, etag string, err error)

	// Put creates the policy p.Code, or replaces it whole. It restarts no stream, and ends the sessions that
	// the new rules refuse. It takes [IfMatch].
	//
	// A document with a field that this SDK does not know is refused with [ErrUnknownFields].
	Put(ctx context.Context, p *Policy, opts ...WriteOption) (*PutPolicyResult, error)

	// Update changes a part of a policy, as [StreamsService.Update] does for a stream.
	Update(ctx context.Context, code string, edit func(*Policy) error) (*PutPolicyResult, error)

	// Delete removes a policy. It fails with [CodePolicyInUse] while a stream or a template names it. It takes
	// [IfMatch].
	Delete(ctx context.Context, code string, opts ...WriteOption) error

	// Status returns who uses a policy, and what it refused.
	Status(ctx context.Context, code string) (*PolicyStatus, error)
}

type policiesService struct{ c *core }

const policiesPath = "/api/v1/policies"

// Policy is a named set of rules that admits the viewers of the streams that name it in PlaybackPolicy. An
// empty list is no rule.
type Policy struct {
	Code            string   `json:"code"` // the key: 1 to 64 of A-Z a-z 0-9 _ -
	Name            string   `json:"name,omitempty"`
	Description     string   `json:"description,omitempty"`
	RequireToken    bool     `json:"require_token,omitempty"`
	TokenSecret     string   `json:"token_secret,omitempty"` // of the policy's own tokens; reads as [Mask]
	AllowIPs        []string `json:"allow_ips,omitempty"`    // addresses and CIDRs
	DenyIPs         []string `json:"deny_ips,omitempty"`
	AllowCountries  []string `json:"allow_countries,omitempty"` // ISO 3166-1 alpha-2
	DenyCountries   []string `json:"deny_countries,omitempty"`
	AllowUserAgents []string `json:"allow_user_agents,omitempty"` // a part of it, in any case
	DenyUserAgents  []string `json:"deny_user_agents,omitempty"`
	AllowedDomains  []string `json:"allowed_domains,omitempty"` // of the Referer, subdomains included

	unknown bool // it was decoded from a document with a field this type lacks
}

// UnmarshalJSON decodes a document, and remembers whether it held a field this type lacks, which a Put
// then refuses to drop.
func (p *Policy) UnmarshalJSON(b []byte) error {
	type plain Policy
	var v plain
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*p = Policy(v)
	p.unknown = hasUnknownFields(b, new(plain))
	return nil
}

func policyPath(code, rest string) (string, error) {
	seg, err := segment("policy code", code)
	return policiesPath + "/" + seg + rest, err
}

func (s *policiesService) List(ctx context.Context) ([]Policy, error) {
	var out struct {
		Policies []Policy `json:"policies"`
	}
	if _, err := s.c.get(ctx, policiesPath, nil, &out); err != nil {
		return nil, err
	}
	return out.Policies, nil
}

func (s *policiesService) Get(ctx context.Context, code string) (p *Policy, etag string, err error) {
	path, err := policyPath(code, "")
	if err != nil {
		return nil, "", err
	}
	p = new(Policy)
	resp, err := s.c.get(ctx, path, nil, p)
	if err != nil {
		return nil, "", err
	}
	return p, etagOf(resp.header), nil
}

// PolicyApplied is what an edit did to a policy.
type PolicyApplied string

// The effects of an edit of a policy.
const (
	PolicyCreated   PolicyApplied = "created"
	PolicyUpdated   PolicyApplied = "updated"
	PolicyUnchanged PolicyApplied = "unchanged"
)

// PutPolicyResult is the answer to a policy's Put.
type PutPolicyResult struct {
	Policy  Policy        `json:"policy"` // as stored, its secret masked
	Applied PolicyApplied `json:"applied"`
	ETag    string        `json:"-"` // the policy's new tag
}

func (s *policiesService) Put(ctx context.Context, p *Policy, opts ...WriteOption) (*PutPolicyResult, error) {
	if p == nil {
		return nil, errors.New("openstreamer: Policies.Put: the policy is nil")
	}
	if p.unknown {
		return nil, ErrUnknownFields
	}
	path, err := policyPath(p.Code, "")
	if err != nil {
		return nil, err
	}
	var out PutPolicyResult
	resp, err := s.c.putJSON(ctx, path, p, &out, opts)
	if err != nil {
		return nil, err
	}
	out.ETag = etagOf(resp.header)
	return &out, nil
}

func (s *policiesService) Update(ctx context.Context, code string, edit func(*Policy) error) (*PutPolicyResult, error) {
	return update(ctx, func() (func() (*PutPolicyResult, error), error) {
		p, etag, err := s.Get(ctx, code)
		if err != nil {
			return nil, err
		}
		if err := edit(p); err != nil {
			return nil, err
		}
		if p.Code != code {
			return nil, errors.New("openstreamer: Policies.Update: the edit changed the code, which is the policy's key")
		}
		return func() (*PutPolicyResult, error) { return s.Put(ctx, p, IfMatch(etag)) }, nil
	})
}

func (s *policiesService) Delete(ctx context.Context, code string, opts ...WriteOption) error {
	path, err := policyPath(code, "")
	if err != nil {
		return err
	}
	return s.c.delete(ctx, path, opts)
}

// PolicyStatus is who uses a policy, and what it refused.
type PolicyStatus struct {
	Code      string           `json:"code"`
	Streams   []string         `json:"streams"`
	Templates []string         `json:"templates"`
	Refused   map[string]int64 `json:"refused"` // the play requests it refused, by reason, such as ip_denied
}

func (s *policiesService) Status(ctx context.Context, code string) (*PolicyStatus, error) {
	path, err := policyPath(code, "/status")
	if err != nil {
		return nil, err
	}
	var out PolicyStatus
	if _, err := s.c.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
