//go:build !windows

package secret

// platformStore is nil outside Windows: the environment is the only store.
func platformStore() Store { return nil }
