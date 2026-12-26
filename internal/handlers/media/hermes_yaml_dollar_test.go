package media

import (
	"strings"
	"testing"
)

func TestHermesYamlDollarValuesAreLiteral(t *testing.T) {
	modelBlock := buildModelBlock("test/model", "http://localhost:20128/v1")
	delegationBlock := buildDelegationBlock("test/model", "http://localhost:20128/v1")
	auxRoleBlock := buildAuxRoleBlock("vision", "test/model", "http://localhost:20128/v1")

	cases := []struct {
		name string
		in   string
		run  func(string) string
		want string
	}{
		{
			name: "model block",
			in:   "model:\n  default: \"old\"\n",
			run:  func(s string) string { return upsertModelBlock(s, modelBlock) },
			want: "api_key: ${OPENAI_API_KEY}",
		},
		{
			name: "model scalar sentinel",
			in:   "model: \"\"\n",
			run:  func(s string) string { return upsertModelBlock(s, modelBlock) },
			want: "api_key: ${OPENAI_API_KEY}",
		},
		{
			name: "delegation block",
			in:   "delegation:\n  model: \"old\"\n",
			run:  func(s string) string { return upsertDelegationBlock(s, delegationBlock) },
			want: "api_key: ${OPENAI_API_KEY}",
		},
		{
			name: "auxiliary role",
			in:   "auxiliary:\n  vision:\n    provider: \"custom\"\n",
			run:  func(s string) string { return upsertHermesAuxRole(s, "vision", auxRoleBlock) },
			want: "api_key: ${OPENAI_API_KEY}",
		},
		{
			name: "env var",
			in:   "OPENAI_API_KEY=old\n",
			run:  func(s string) string { return upsertEnvVar(s, "OPENAI_API_KEY", "${OPENAI_API_KEY}") },
			want: "OPENAI_API_KEY=${OPENAI_API_KEY}",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.run(tc.in)
			if !strings.Contains(got, tc.want) {
				t.Errorf("dollar placeholder was expanded:\nwant substring: %q\ngot:\n%s", tc.want, got)
			}
		})
	}
}
