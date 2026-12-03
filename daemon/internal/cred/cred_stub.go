//go:build !windows

package cred

import "errors"

func readOSCredential(target string) ([]byte, string, error) {
	return nil, "", errors.New("Windows Credential Manager is only supported on Windows")
}

func writeOSCredential(target, userName string, blob []byte) error {
	return errors.New("Windows Credential Manager is only supported on Windows")
}
