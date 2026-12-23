package auth

import (
	"context"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func backendName() string { return "windows-dpapi" }

func seal(ctx context.Context, path, id, secret string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data := []byte(secret)
	defer clear(data)
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	if err := windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output); err != nil {
		return nil, fmt.Errorf("Windows DPAPI cannot protect credential")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	runtime.KeepAlive(data)
	return append([]byte(nil), unsafe.Slice(output.Data, output.Size)...), nil
}

func unseal(ctx context.Context, path, id string, data []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", fmt.Errorf("missing DPAPI ciphertext")
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	if err := windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output); err != nil {
		return "", fmt.Errorf("Windows DPAPI cannot unlock credential for this user")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	plain := unsafe.Slice(output.Data, output.Size)
	defer clear(plain)
	return string(plain), nil
}

func removeSecret(ctx context.Context, path, id string) error { return ctx.Err() }
