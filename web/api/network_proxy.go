package api

import "github.com/gin-gonic/gin"

// Network proxies: access (BeaconLabs server guard + LuckPerms), free ports and spin-up (docs/features/network.md).
// Every handler answers 501 until its part is built.

func netGetAccess(c *gin.Context) { netNotImplemented(c) }

func netFreePorts(c *gin.Context) { netNotImplemented(c) }

func netSpinUp(c *gin.Context) { netNotImplemented(c) }
