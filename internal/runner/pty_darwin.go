//go:build darwin

package runner

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	tiocPtyGrant = 0x20007454 // TIOCPTYGRANT
	tiocPtyUnlk  = 0x20007452 // TIOCPTYUNLK
	tiocPtyGname = 0x40807453 // TIOCPTYGNAME (128-byte buffer)
	tiocSWinsz   = 0x80087467 // TIOCSWINSZ
)

type ptyWinsize struct {
	Rows uint16
	Cols uint16
	X    uint16
	Y    uint16
}

// openPTY 使用纯 Go 标准库系统调用在 macOS 上打开一对伪终端 (ptmx / tty)。
func openPTY(rows, cols uint16) (master *os.File, slave *os.File, err error) {
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("打开 /dev/ptmx 失败: %w", err)
	}
	defer func() {
		if err != nil {
			_ = ptmx.Close()
		}
	}()

	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, ptmx.Fd(), tiocPtyGrant, 0); errno != 0 {
		return nil, nil, fmt.Errorf("TIOCPTYGRANT 失败: %w", errno)
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, ptmx.Fd(), tiocPtyUnlk, 0); errno != 0 {
		return nil, nil, fmt.Errorf("TIOCPTYUNLK 失败: %w", errno)
	}

	var nameBuf [128]byte
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, ptmx.Fd(), tiocPtyGname, uintptr(unsafe.Pointer(&nameBuf[0]))); errno != 0 {
		return nil, nil, fmt.Errorf("TIOCPTYGNAME 失败: %w", errno)
	}
	end := bytes.IndexByte(nameBuf[:], 0)
	if end <= 0 {
		return nil, nil, fmt.Errorf("无法获取 PTY 从设备路径")
	}
	slaveName := string(nameBuf[:end])

	if rows > 0 && cols > 0 {
		ws := ptyWinsize{Rows: rows, Cols: cols}
		_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, ptmx.Fd(), tiocSWinsz, uintptr(unsafe.Pointer(&ws)))
	}

	tty, err := os.OpenFile(slaveName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("打开 PTY 从设备 %s 失败: %w", slaveName, err)
	}
	return ptmx, tty, nil
}

// startCommandWithPTY 将命令绑定到独立会话与控制终端启动，返回主端文件句柄。
func startCommandWithPTY(cmd *exec.Cmd) (*os.File, error) {
	master, slave, err := openPTY(30, 120)
	if err != nil {
		return nil, err
	}

	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, err
	}
	// 子进程已继承 slave，父进程立即关闭 slave，确保子进程退出时 master 能正常收到 EOF/EIO
	_ = slave.Close()
	return master, nil
}
