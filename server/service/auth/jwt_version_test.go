package auth

import (
	"math"
	"strconv"
	"testing"
)

func TestNextSigningKeyVersion(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		want int
	}{
		{name: "empty", want: 1},
		{name: "numeric order", keys: []string{"signing_key_v9", "signing_key_v11", "signing_key_v2"}, want: 12},
		{name: "ignores other and malformed keys", keys: []string{
			"signing_key_v2", "signingXkeyYv200", "signing_key_v900x", "signing_key_v-5", "active_version",
		}, want: 3},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := nextSigningKeyVersion(test.keys)
			if err != nil || got != test.want {
				t.Fatalf("nextSigningKeyVersion() = %d, %v; want %d, nil", got, err, test.want)
			}
		})
	}
	if _, err := nextSigningKeyVersion([]string{JWT_KEY_PREFIX + strconv.Itoa(math.MaxInt)}); err == nil {
		t.Fatal("expected version exhaustion to return an error")
	}
}
