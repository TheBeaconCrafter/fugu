package steamgamedl

import (
	"strings"
	"testing"
)

func Test_getLatestVersion(t *testing.T) {
	t.Run("resolved dd versions", func(t *testing.T) {
		got, err := getLatestVersion()
		if err != nil {
			// this calls the live GitHub API, which rate limits shared CI runners
			if strings.Contains(err.Error(), "status code: 403") || strings.Contains(err.Error(), "status code: 429") {
				t.Skipf("GitHub API unavailable: %v", err)
			}
			t.Errorf("getLatestVersion() error = %v", err)
			return
		}
		if got == "" {
			t.Errorf("getLatestVersion() got no link")
		}
	})
}
