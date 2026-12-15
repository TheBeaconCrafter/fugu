package main

import (
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/demo/seed"
	"github.com/stretchr/testify/assert"
)

// TestDemoWarmupOptionsUseSeededClientSecret: the seeder derives the OAuth2 client
// secret from the demo password, so the warm-up must log in with the same secret.
func TestDemoWarmupOptionsUseSeededClientSecret(t *testing.T) {
	opts := demoWarmupOptions("http://127.0.0.1:8080", seed.DefaultPassword, time.Minute)
	assert.Equal(t, seed.DemoClientID, opts.ClientID)
	assert.Equal(t, seed.DemoClientSecret, opts.ClientSecret)
	assert.Equal(t, "http://127.0.0.1:8080", opts.BaseURL)
	assert.Equal(t, time.Minute, opts.ReadyTimeout)

	opts = demoWarmupOptions("http://127.0.0.1:8080", "correct horse battery", time.Minute)
	assert.Equal(t, seed.ClientSecret("correct horse battery"), opts.ClientSecret)
	assert.NotEqual(t, seed.DemoClientSecret, opts.ClientSecret)
}
