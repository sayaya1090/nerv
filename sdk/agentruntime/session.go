package agentruntime

import (
	"bufio"
	"encoding/json"
	"strings"
)

func (p *Profile) SessionID(raw string) string {
	if p == nil {
		return ""
	}
	rule := p.p.Session
	sc := bufio.NewScanner(strings.NewReader(raw))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	var found string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		var id string
		if strings.HasPrefix(line, "{") {
			var ev map[string]json.RawMessage
			if json.Unmarshal([]byte(line), &ev) != nil {
				continue
			}
			field := func(k string) string {
				var v string
				if json.Unmarshal(ev[k], &v) != nil {
					return ""
				}
				return strings.TrimSpace(v)
			}
			if rule.Event != "" && field("type") == rule.Event {
				id = field(rule.EventField)
			}
			if id == "" {
				id = field(rule.Field)
			}
		} else if rule.Prefix != "" && strings.HasPrefix(line, rule.Prefix) {
			id = strings.TrimSpace(strings.TrimPrefix(line, rule.Prefix))
		}
		if id != "" {
			if !rule.Last {
				return id
			}
			found = id
		}
	}
	return found
}
