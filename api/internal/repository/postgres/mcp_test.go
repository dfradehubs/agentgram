package postgres

import (
	"testing"

	"github.com/dfradehubs/agentgram-api/internal/models"
)

func TestUnmarshalToolPolicy(t *testing.T) {
	for _, empty := range []string{"", "{}", `{"rules":[]}`} {
		if p := unmarshalToolPolicy([]byte(empty)); p != nil {
			t.Errorf("%q = %+v, want no policy", empty, p)
		}
	}
	for _, broken := range []string{`[]`, `{"rules":{}}`, `{"rules":[{"pattern":1}]}`} {
		p := unmarshalToolPolicy([]byte(broken))
		if d := p.Decide(models.ToolRequest{Tool: "any", Email: "a@example.com"}); d.Allowed || d.Message == "" {
			t.Errorf("%s: an unreadable policy must deny every tool, got %+v", broken, d)
		}
	}
}
