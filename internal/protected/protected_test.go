package protected

import "testing"

func TestIsNamespace(t *testing.T) {
	tests := []struct {
		ns   string
		want bool
	}{
		{ns: "kube-system", want: true},
		{ns: "kube-public", want: true},
		{ns: "kube-node-lease", want: true},
		{ns: "default", want: false},
		{ns: "kube-system-tools", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.ns, func(t *testing.T) {
			if got := IsNamespace(tc.ns); got != tc.want {
				t.Errorf("IsNamespace(%q) = %v, want %v", tc.ns, got, tc.want)
			}
		})
	}
}
