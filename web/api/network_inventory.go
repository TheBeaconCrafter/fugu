package api

import "github.com/gin-gonic/gin"

// Network inventory: overview, members, groups, plugin matrix, catalog and artifacts (docs/features/network.md).
// Every handler answers 501 until its part is built.

func netOverview(c *gin.Context) { netNotImplemented(c) }

func netGetMember(c *gin.Context) { netNotImplemented(c) }

func netPutMember(c *gin.Context) { netNotImplemented(c) }

func netRefreshMembers(c *gin.Context) { netNotImplemented(c) }

func netListGroups(c *gin.Context) { netNotImplemented(c) }

func netCreateGroup(c *gin.Context) { netNotImplemented(c) }

func netGetGroup(c *gin.Context) { netNotImplemented(c) }

func netPutGroup(c *gin.Context) { netNotImplemented(c) }

func netDeleteGroup(c *gin.Context) { netNotImplemented(c) }

func netPluginMatrix(c *gin.Context) { netNotImplemented(c) }

func netCatalogVersions(c *gin.Context) { netNotImplemented(c) }

func netCatalogBuilds(c *gin.Context) { netNotImplemented(c) }

func netCatalogPluginSearch(c *gin.Context) { netNotImplemented(c) }

func netCatalogPluginVersions(c *gin.Context) { netNotImplemented(c) }

func netListArtifacts(c *gin.Context) { netNotImplemented(c) }

func netUploadArtifact(c *gin.Context) { netNotImplemented(c) }

func netDeleteArtifact(c *gin.Context) { netNotImplemented(c) }
