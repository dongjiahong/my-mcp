package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"
)

const (
	DefaultHeadLimit = 16 * 1024 // 保留前 16 KB（启动上下文）
	DefaultTailLimit = 64 * 1024 // 保留后 64 KB（末尾报错堆栈）
	MaxSpillBytes    = 8 * 1024 * 1024 // 单任务日志落盘上限 8 MB，保护磁盘空间
)

// HeadTailBuffer 在内存中同时保留头部和尾部输出，超长时按需溢出到临时日志文件。
type HeadTailBuffer struct {
	mu          sync.Mutex
	headLimit   int
	tailLimit   int
	head        []byte
	tail        []byte // 环形切片，最多保留 tailLimit 字节
	tailStart   int    // 环形起点
	tailFull    bool
	totalBytes  int64
	truncated   bool
	spillDir    string
	spillName   string
	spillFile   *os.File
	spillPath   string
	spillBytes  int64
	spillCapped bool
}

func NewHeadTailBuffer(headLimit, tailLimit int, spillDir, spillName string) *HeadTailBuffer {
	if headLimit <= 0 {
		headLimit = DefaultHeadLimit
	}
	if tailLimit <= 0 {
		tailLimit = DefaultTailLimit
	}
	return &HeadTailBuffer{
		headLimit: headLimit,
		tailLimit: tailLimit,
		spillDir:  spillDir,
		spillName: spillName,
	}
}

func (b *HeadTailBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	n := len(p)
	b.totalBytes += int64(n)

	// 1. 优先填满 head
	rem := p
	if len(b.head) < b.headLimit {
		need := b.headLimit - len(b.head)
		if len(rem) <= need {
			b.head = append(b.head, rem...)
			return n, nil
		}
		b.head = append(b.head, rem[:need]...)
		rem = rem[need:]
	}

	// 2. 超过 headLimit 后，进入 tail 环形缓冲
	if b.tail == nil {
		b.tail = make([]byte, 0, b.tailLimit)
	}

	// 如果尚未溢盘，且总写入超过 head+tail，则延迟创建临时日志文件
	if b.spillFile == nil && b.spillDir != "" && b.spillName != "" &&
		b.totalBytes > int64(b.headLimit+b.tailLimit) {
		b.initSpillLocked()
	}

	// 将超出部分写入 tail 环形缓冲
	for _, ch := range rem {
		if len(b.tail) < b.tailLimit {
			b.tail = append(b.tail, ch)
		} else {
			b.truncated = true
			b.tailFull = true
			b.tail[b.tailStart] = ch
			b.tailStart = (b.tailStart + 1) % b.tailLimit
		}
	}

	// 如果已经开启落盘，追加本次超出 head 的字节（避免重复写入已刷盘的 head）
	if b.spillFile != nil && !b.spillCapped {
		b.writeSpillLocked(rem)
	}

	return n, nil
}

func (b *HeadTailBuffer) initSpillLocked() {
	if err := os.MkdirAll(b.spillDir, 0o700); err != nil {
		return
	}
	fullPath := filepath.Join(b.spillDir, b.spillName)
	f, err := os.OpenFile(fullPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	b.spillFile = f
	b.spillPath = fullPath
	// 先把内存中已有的 head + tail 刷入文件
	b.writeSpillLocked(b.head)
	b.writeSpillLocked(b.orderedTailLocked())
}

func (b *HeadTailBuffer) writeSpillLocked(data []byte) {
	if b.spillFile == nil || b.spillCapped || len(data) == 0 {
		return
	}
	remain := int64(MaxSpillBytes) - b.spillBytes
	if remain <= 0 {
		b.spillCapped = true
		return
	}
	toWrite := data
	if int64(len(toWrite)) > remain {
		toWrite = toWrite[:remain]
		b.spillCapped = true
	}
	written, err := b.spillFile.Write(toWrite)
	if err == nil {
		b.spillBytes += int64(written)
	}
}

func (b *HeadTailBuffer) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.spillFile != nil {
		_ = b.spillFile.Close()
		b.spillFile = nil
	}
}

func (b *HeadTailBuffer) orderedTailLocked() []byte {
	if len(b.tail) == 0 {
		return nil
	}
	if !b.tailFull {
		out := make([]byte, len(b.tail))
		copy(out, b.tail)
		return out
	}
	out := make([]byte, len(b.tail))
	first := copy(out, b.tail[b.tailStart:])
	copy(out[first:], b.tail[:b.tailStart])
	return out
}

// Snapshot 返回可供模型直接阅读的文本视图、总字节数、是否截断以及溢盘日志路径。
func (b *HeadTailBuffer) Snapshot() (text string, totalBytes int64, truncated bool, logPath string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	totalBytes = b.totalBytes
	truncated = b.truncated
	logPath = b.spillPath

	if len(b.head) == 0 && len(b.tail) == 0 {
		return "", totalBytes, false, logPath
	}

	if !b.truncated {
		combined := make([]byte, 0, len(b.head)+len(b.tail))
		combined = append(combined, b.head...)
		combined = append(combined, b.orderedTailLocked()...)
		return string(combined), totalBytes, false, logPath
	}

	headSafe := trimInvalidUTF8Suffix(b.head)
	tailSafe := trimInvalidUTF8Prefix(b.orderedTailLocked())
	omitted := b.totalBytes - int64(len(headSafe)) - int64(len(tailSafe))
	if omitted < 0 {
		omitted = 0
	}

	notice := fmt.Sprintf("\n\n... [中间省略约 %d 字节，保留头 %d KB + 尾 %d KB", omitted, b.headLimit/1024, b.tailLimit/1024)
	if b.spillPath != "" {
		notice += fmt.Sprintf("；完整日志已写入 %s，可用 read_task_log 按行查阅", b.spillPath)
	}
	notice += "] ...\n\n"

	return string(headSafe) + notice + string(tailSafe), totalBytes, true, logPath
}

func trimInvalidUTF8Suffix(data []byte) []byte {
	for len(data) > 0 && len(data) <= len(data) {
		r, size := utf8.DecodeLastRune(data)
		if r == utf8.RuneError && size == 1 {
			data = data[:len(data)-1]
			continue
		}
		break
	}
	return data
}

func trimInvalidUTF8Prefix(data []byte) []byte {
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		if r == utf8.RuneError && size == 1 {
			data = data[1:]
			continue
		}
		break
	}
	return data
}
