//go:build windows

package cred

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
)

type credentialW struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        syscall.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

var (
	advapi32      = syscall.NewLazyDLL("advapi32.dll")
	procCredRead  = advapi32.NewProc("CredReadW")
	procCredWrite = advapi32.NewProc("CredWriteW")
	procCredFree  = advapi32.NewProc("CredFree")
)

func readOSCredential(target string) ([]byte, string, error) {
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return nil, "", err
	}
	var credPtr *credentialW
	r1, _, lastErr := procCredRead.Call(
		uintptr(unsafe.Pointer(targetPtr)),
		uintptr(credTypeGeneric),
		0,
		uintptr(unsafe.Pointer(&credPtr)),
	)
	if r1 == 0 {
		return nil, "", fmt.Errorf("CredReadW failed: %w", lastErr)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(credPtr)))

	if credPtr == nil {
		return nil, "", errors.New("CredReadW returned nil pointer")
	}

	blob := make([]byte, credPtr.CredentialBlobSize)
	if credPtr.CredentialBlobSize > 0 && credPtr.CredentialBlob != nil {
		src := unsafe.Slice(credPtr.CredentialBlob, credPtr.CredentialBlobSize)
		copy(blob, src)
	}

	var userName string
	if credPtr.UserName != nil {
		userName = utf16PtrToString(credPtr.UserName)
	}
	return blob, userName, nil
}

func writeOSCredential(target, userName string, blob []byte) error {
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	userPtr, err := syscall.UTF16PtrFromString(userName)
	if err != nil {
		return err
	}
	var blobPtr *byte
	if len(blob) > 0 {
		blobPtr = &blob[0]
	}
	c := credentialW{
		Type:               credTypeGeneric,
		TargetName:         targetPtr,
		CredentialBlobSize: uint32(len(blob)),
		CredentialBlob:     blobPtr,
		Persist:            credPersistLocalMachine,
		UserName:           userPtr,
	}
	r1, _, lastErr := procCredWrite.Call(
		uintptr(unsafe.Pointer(&c)),
		0,
	)
	if r1 == 0 {
		return fmt.Errorf("CredWriteW failed: %w", lastErr)
	}
	return nil
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var units []uint16
	for i := 0; i < 4096; i++ {
		v := *(*uint16)(unsafe.Add(unsafe.Pointer(p), uintptr(i)*2))
		if v == 0 {
			break
		}
		units = append(units, v)
	}
	return syscall.UTF16ToString(units)
}
