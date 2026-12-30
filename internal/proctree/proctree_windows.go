// Package proctree holds a program that was started together with everything it starts itself, so that they can be ended together, and nothing else.
package proctree

import (
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Tree holds the program and everything it starts. They end together, also when this program itself ends or crashes.
type Tree struct{ job windows.Handle }

// Prepare is for a program that is to be held, before it starts: it gets no window.
func Prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// Hold takes hold of a program that has just started. What it started before that is not part of the tree.
func Hold(pid int) (*Tree, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err == nil {
		var p windows.Handle
		if p, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
			err = windows.AssignProcessToJobObject(job, p)
			windows.CloseHandle(p)
		}
	}
	if err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	return &Tree{job}, nil
}

// End ends all of them. Once.
func (t *Tree) End() {
	windows.TerminateJobObject(t.job, 1)
	windows.CloseHandle(t.job)
}
