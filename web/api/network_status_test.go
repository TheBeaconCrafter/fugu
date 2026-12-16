package api

import (
	"net/http"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
)

func TestNetStatusForCatalogErrors(t *testing.T) {
	assert.Equal(t, http.StatusTooManyRequests, netStatusFor(network.ErrCatalogRateLimited))
	assert.Equal(t, http.StatusBadGateway, netStatusFor(network.ErrCatalogUpstream))
	assert.Equal(t, http.StatusBadRequest, netStatusFor(network.Invalid("unknown inputs: x")))
	assert.Equal(t, http.StatusNotFound, netStatusFor(network.ErrNotFound))
}
