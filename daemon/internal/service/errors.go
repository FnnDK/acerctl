package service

import (
	"fmt"

	"github.com/godbus/dbus/v5"
)

const errBase = "io.github.fnndk.Acerd1.Error."

func newNotSupportedError(what string) *dbus.Error {
	return dbus.NewError(errBase+"NotSupported", []interface{}{what + " is not available on this hardware"})
}

func newNotAllowedError(format string, args ...interface{}) *dbus.Error {
	return dbus.NewError(errBase+"NotAllowed", []interface{}{fmt.Sprintf(format, args...)})
}

func newInvalidError(format string, args ...interface{}) *dbus.Error {
	return dbus.NewError(errBase+"InvalidArgument", []interface{}{fmt.Sprintf(format, args...)})
}

func newHardwareError(err error) *dbus.Error {
	return dbus.NewError(errBase+"Hardware", []interface{}{err.Error()})
}

func newDeniedError(action string) *dbus.Error {
	return dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", []interface{}{"not authorized for " + action})
}
