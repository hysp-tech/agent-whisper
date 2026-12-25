//go:build !darwin || !cgo

package desktop

type keychainVault struct{}

func (keychainVault) put(string, string) error   { return errKeychain }
func (keychainVault) get(string) (string, error) { return "", errKeychain }
func (keychainVault) remove(string) error        { return errKeychain }
