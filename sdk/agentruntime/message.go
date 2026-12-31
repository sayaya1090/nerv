package agentruntime

import "slices"

type Request struct {
	Interface string `json:"interface"`
	RunID     string `json:"run_id"`
	Operation string `json:"operation"`
	Model     string `json:"model,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
}

func (p *Profile) Request(raw []byte) (Request, error) {
	var r Request
	if p == nil || strict(raw, &r) != nil || r.Interface != Interface || !name.MatchString(r.RunID) || !slices.Contains(p.p.Operations, r.Operation) {
		return Request{}, ErrInvalid
	}
	if (r.Operation == "probe" || r.Operation == "interrupt") && (r.Model != "" || r.Prompt != "") {
		return Request{}, ErrInvalid
	}
	return r, nil
}

type Usage struct {
	Input  uint64 `json:"input_tokens"`
	Output uint64 `json:"output_tokens"`
}
type Event struct {
	RunID string `json:"run_id"`
	Seq   uint64 `json:"seq"`
	Type  string `json:"type"`
	Text  string `json:"text,omitempty"`
	Usage *Usage `json:"usage,omitempty"`
}

// Stream is owned by a single call reader. A protocol error poisons the stream.
type Stream struct {
	id            string
	seq           uint64
	done, invalid bool
}

func (r Request) Stream() *Stream { return &Stream{id: r.RunID} }
func (s *Stream) Accept(raw []byte) (Event, error) {
	var e Event
	if s.invalid || s.done || strict(raw, &e) != nil || e.RunID != s.id || s.id == "" || e.Seq != s.seq+1 {
		s.invalid = true
		return Event{}, ErrInvalid
	}
	switch e.Type {
	case "output":
		s.invalid = e.Text == "" || e.Usage != nil
	case "completed":
		s.done = true
		s.invalid = e.Text != ""
	case "failed":
		s.done = true
		s.invalid = e.Usage != nil
	default:
		s.invalid = true
	}
	if s.invalid {
		return Event{}, ErrInvalid
	}
	s.seq = e.Seq
	return e, nil
}
func (s *Stream) Finish() error {
	if s.invalid || !s.done {
		return ErrInvalid
	}
	return nil
}
