package stackpolicy

import "testing"

func TestEvaluate_A2AKeyIsMalformed(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "plain",
			body: "name: demo\nmcp-servers:\n  - name: agent\n    a2a: {card: 'https://example.com/card'}\n",
		},
		{
			name: "beside dynamic command",
			body: "name: demo\nmcp-servers:\n  - name: agent\n    a2a: {}\n    command: [\"${CMD}\"]\n",
		},
		{
			name: "dynamic scalar",
			body: "name: demo\nmcp-servers:\n  - name: agent\n    a2a: ${A2A}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			policy := write(t, dir, "policy.yaml", policyYAML(RuleExplicitImageDigests, RuleDenyLocalCommandServers))
			stack := write(t, dir, "stack.yaml", tc.body)
			r := Evaluate(t.Context(), stack, policy)
			if r.Accepted {
				t.Fatalf("a2a key accepted: %+v", r)
			}
			if !hasDiag(r, reasonMalformedServer) {
				t.Fatalf("missing malformed diagnostic: %+v", r.Diagnostics)
			}
			if hasOutcome(r, RuleExplicitImageDigests, OutcomeUnknown, reasonUnknownApplicability) ||
				hasOutcome(r, RuleDenyLocalCommandServers, OutcomeUnknown, reasonUnknownApplicability) {
				t.Fatalf("unknown applicability for an a2a key: %+v", r.Results)
			}
			for _, ex := range r.Coverage.Exclusions {
				if ex.ReasonCode == reasonNonImage && ex.Count != 0 {
					t.Fatalf("a2a server counted as non-image: %+v", r.Coverage.Exclusions)
				}
			}
		})
	}
}
