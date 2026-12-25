//go:build !linux

package main

import (
	"errors"
	"os"
)

func tryExecutionLock(*os.File) error {
	return errors.New("claim execution locks require Linux")
}
