package device

import "testing"

func TestParseLoginSessionProbe(t *testing.T) {
	tests := []struct {
		name  string
		body  string
		want  bool
		known bool
	}{
		{
			name:  "standard success",
			body:  `[{"jsonrpc":"2.0","id":1,"result":[0,{"access":true}]}]`,
			want:  true,
			known: true,
		},
		{
			name:  "access denied still proves session",
			body:  `[{"jsonrpc":"2.0","id":1,"result":[0,{"access":false}]}]`,
			want:  true,
			known: true,
		},
		{
			name:  "invalid session code",
			body:  `[{"jsonrpc":"2.0","id":1,"result":[6]}]`,
			want:  false,
			known: true,
		},
		{
			name:  "access denied is unknown",
			body:  `[{"jsonrpc":"2.0","id":1,"error":{"code":-32002,"message":"Access denied"}}]`,
			want:  false,
			known: false,
		},
		{
			name:  "malformed response",
			body:  `{"message":"login page"}`,
			want:  false,
			known: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, known := parseLoginSessionProbe([]byte(test.body))
			if got != test.want || known != test.known {
				t.Fatalf("parseLoginSessionProbe() = (%v, %v), want (%v, %v)", got, known, test.want, test.known)
			}
		})
	}
}

func TestLoginResultCode(t *testing.T) {
	tests := []struct {
		value any
		want  int
		ok    bool
	}{
		{value: float64(0), want: 0, ok: true},
		{value: int64(3), want: 3, ok: true},
		{value: " 1 ", want: 1, ok: true},
		{value: nil, want: 0, ok: false},
		{value: "invalid", want: 0, ok: false},
	}

	for _, test := range tests {
		got, ok := loginResultCode(test.value)
		if got != test.want || ok != test.ok {
			t.Fatalf("loginResultCode(%v) = (%d, %v), want (%d, %v)", test.value, got, ok, test.want, test.ok)
		}
	}
}
