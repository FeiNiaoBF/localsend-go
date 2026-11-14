//go:build !windows && !unix

package discovery

import "syscall"

func reusePortControl(_, _ string, _ syscall.RawConn) error {
	return nil
}
