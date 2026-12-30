//go:build !windows

package tag

func PCSCReaders() []string { return nil }

func withCard(string, func(transmitter, string) error) error { return ErrNoReader }
