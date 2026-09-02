//go:build !linux

package main

func detachFactoryResetSDCard() (bool, error) {
	return false, nil
}

func restoreFactoryResetSDCard(_ string, _ bool) error {
	return nil
}

func reopenFactoryResetLog(_ string) error {
	return nil
}
