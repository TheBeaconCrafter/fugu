// Package contract holds HTTP API contract tests for the panel.
//
// The tests pin the JSON shape (field names and JSON types) and the status
// codes of the main panel endpoints, so that refactors, performance work and
// rebranding cannot silently break compatibility with upstream API clients.
//
// Unlike web/tests, these tests never start a listener, a daemon, SFTP or
// any game server, and never touch the network: every request is served
// in-process against a fresh SQLite database in a temporary directory.
//
// Run with:
//
//	go test ./web/contract/
package contract
