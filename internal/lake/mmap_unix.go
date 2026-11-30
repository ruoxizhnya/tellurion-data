//go:build unix

package lake

import (
	"fmt"
	"os"
	"syscall"
)

// mmapFile 用 mmap(2) 把数据文件映射成只读视图（PROT_READ + MAP_SHARED）。
//
// 返回的切片直接指向页缓存上的文件字节（不经 Go 堆）；release 负责 munmap 并关文件。
func mmapFile(path string) ([]byte, func() error, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, mappingError(path, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, mappingError(path, err)
	}
	size := info.Size()
	if size <= 0 {
		_ = file.Close()
		return nil, nil, mappingError(path, fmt.Errorf("文件为空，无法映射"))
	}
	if size != int64(int(size)) {
		_ = file.Close()
		return nil, nil, mappingError(path, fmt.Errorf("文件过大: %d 字节", size))
	}

	view, err := syscall.Mmap(int(file.Fd()), 0, int(size), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		_ = file.Close()
		return nil, nil, mappingError(path, fmt.Errorf("mmap: %w", err))
	}
	release := func() error {
		firstErr := error(nil)
		if err := syscall.Munmap(view); err != nil {
			firstErr = fmt.Errorf("lake: munmap 失败: %w", err)
		}
		if err := file.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("lake: 关闭数据文件失败: %w", err)
		}
		return firstErr
	}
	return view, release, nil
}
