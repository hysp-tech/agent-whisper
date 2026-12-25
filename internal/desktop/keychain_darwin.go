//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework Security
#include <stdlib.h>
int envPut(const char *, const char *);
char *envGet(const char *);
int envRemove(const char *);
*/
import "C"
import "unsafe"

// Never put user values in process arguments or shell commands.
type keychainVault struct{}

func (keychainVault) put(account, value string) error {
	a, v := C.CString(account), C.CString(value)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(v))
	if C.envPut(a, v) != 0 {
		return errKeychain
	}
	return nil
}
func (keychainVault) get(account string) (string, error) {
	a := C.CString(account)
	defer C.free(unsafe.Pointer(a))
	v := C.envGet(a)
	if v == nil {
		return "", errKeychain
	}
	defer C.free(unsafe.Pointer(v))
	return C.GoString(v), nil
}
func (keychainVault) remove(account string) error {
	a := C.CString(account)
	defer C.free(unsafe.Pointer(a))
	if C.envRemove(a) != 0 {
		return errKeychain
	}
	return nil
}
