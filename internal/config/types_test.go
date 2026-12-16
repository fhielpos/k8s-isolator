package config

import "testing"

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		config  string
		wantErr bool
	}{
		{
			name: "valid entry",
			config: `
isolate:
- name: incident
  a: {namespace: lumen, selector: {app: api}}
  b: {namespace: nettle, selector: {app: api}}
`,
		},
		{
			name:   "empty config",
			config: ``,
		},
		{
			name: "missing name",
			config: `
isolate:
- a: {namespace: lumen, selector: {app: api}}
  b: {namespace: nettle, selector: {app: api}}
`,
			wantErr: true,
		},
		{
			name: "duplicate name",
			config: `
isolate:
- name: incident
  a: {namespace: lumen, selector: {app: api}}
  b: {namespace: nettle, selector: {app: api}}
- name: incident
  a: {namespace: lumen, selector: {app: courier}}
  b: {namespace: orbit, selector: {app: api}}
`,
			wantErr: true,
		},
		{
			// An empty namespace would list and select across every namespace.
			name: "missing namespace",
			config: `
isolate:
- name: incident
  a: {selector: {app: api}}
  b: {namespace: nettle, selector: {app: api}}
`,
			wantErr: true,
		},
		{
			// An empty selector would select every pod in the namespace.
			name: "missing selector",
			config: `
isolate:
- name: incident
  a: {namespace: lumen, selector: {app: api}}
  b: {namespace: nettle}
`,
			wantErr: true,
		},
		{
			name: "empty selector",
			config: `
isolate:
- name: incident
  a: {namespace: lumen, selector: {}}
  b: {namespace: nettle, selector: {app: api}}
`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.config))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Parse() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
