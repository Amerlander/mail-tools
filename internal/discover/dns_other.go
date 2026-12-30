//go:build !darwin

package discover

import "net"

func systemResolver() Resolver { return net.DefaultResolver }
