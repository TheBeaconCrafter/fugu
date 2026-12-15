//go:build !(linux || darwin)

package backup

func lockMigration(string) (func(), error) { return func() {}, nil }
