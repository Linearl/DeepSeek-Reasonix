//go:build !windows && !darwin

package tray

import "github.com/godbus/dbus/v5"

func TraySupported() bool {
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return false
	}
	defer conn.Close()
	return conn.Auth(nil) == nil && conn.Hello() == nil
}
