package fsboundary

import (
	"syscall"

	"golang.org/x/sys/unix"
)

func changeTimeNS(st *syscall.Stat_t) int64 {
	return st.Ctimespec.Nano()
}

// unixChangeTimeNS is changeTimeNS for the x/sys/unix stat type.
func unixChangeTimeNS(st *unix.Stat_t) int64 {
	return st.Ctim.Nano()
}
