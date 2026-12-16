package network

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSoftwareSummary(t *testing.T) {
	assert.Equal(t, "NeoForge", SoftwareDisplayName(SoftwareNeoForge))
	assert.Equal(t, "somecore", SoftwareDisplayName("somecore"))
	p := &ServerSoftwarePlan{Items: []SoftwarePlanItem{
		{Change: SoftwareKindSoftware, Name: SoftwarePaper, To: "1.21.5 build 7"},
		{Change: "update", Name: "LuckPerms", To: "5.4.145"},
		{Change: "install", Name: "Chunky", To: "1.4"},
		{Change: "remove", Name: "ViaVersion"},
	}}
	assert.Equal(t, "Software: update Paper to 1.21.5 build 7, update LuckPerms to 5.4.145, install Chunky 1.4, remove ViaVersion", softwareSummary(p))
	assert.Equal(t, "Software: nothing to change", softwareSummary(&ServerSoftwarePlan{}))
}
