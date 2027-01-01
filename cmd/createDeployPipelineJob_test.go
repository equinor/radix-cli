package cmd

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func Test_validateCommitID(t *testing.T) {
	sha1 := strings.Repeat("0123456789abcdef", 2) + "01234567"
	sha256 := strings.Repeat("0123456789abcdef", 4)
	for _, tt := range []struct {
		name     string
		commitID string
		valid    bool
	}{
		{"omitted", "", true},
		{"SHA-1", sha1, true},
		{"SHA-256", sha256, true},
		{"39 characters", sha1[:39], false},
		{"41 characters", sha1 + "0", false},
		{"63 characters", sha256[:63], false},
		{"65 characters", sha256 + "0", false},
		{"non-hex SHA-1", "g" + sha1[1:], false},
		{"non-hex SHA-256", sha256[:63] + "g", false},
		{"uppercase", strings.ToUpper(sha256), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCommitID(tt.commitID)
			if tt.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}
