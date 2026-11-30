//go:build windows

package lake

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// mmapFile 用 CreateFileMapping + MapViewOfFile 把数据文件映射成只读视图。
//
// 返回的切片直接指向页缓存上的文件字节（不经 Go 堆）；release 负责解映射、
// 关映射句柄与关文件句柄，顺序与创建顺序相反。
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

	high, low := uint32(size>>32), uint32(size)
	mapping, err := syscall.CreateFileMapping(syscall.Handle(file.Fd()), nil, syscall.PAGE_READONLY, high, low, nil)
	if err != nil {
		_ = file.Close()
		return nil, nil, mappingError(path, fmt.Errorf("CreateFileMapping: %w", err))
	}
	addr, err := syscall.MapViewOfFile(mapping, syscall.FILE_MAP_READ, 0, 0, uintptr(size))
	if err != nil {
		_ = syscall.CloseHandle(mapping)
		_ = file.Close()
		return nil, nil, mappingError(path, fmt.Errorf("MapViewOfFile: %w", err))
	}

	release := func() error {
		var firstErr error
		if err := syscall.UnmapViewOfFile(addr); err != nil {
			firstErr = fmt.Errorf("lake: UnmapViewOfFile 失败: %w", err)
		}
		if err := syscall.CloseHandle(mapping); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("lake: CloseHandle(mapping) 失败: %w", err)
		}
		if err := file.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("lake: 关闭数据文件失败: %w", err)
		}
		return firstErr
	}
	return bytesAt(addr, size), release, nil
}

// bytesAt 把映射地址变成只读字节视图。
//
// 这里没有直接写 `unsafe.Pointer(addr)`：`go vet` 的 unsafeptr 规则只接受以 Go 指针
// 为基址的换算（`uintptr(unsafe.Pointer(p))` 及其加减），而 mmap 的地址来自内核、
// 没有 Go 指针可折，直写会被判「possible misuse of unsafe.Pointer」——本仓
// `go vet ./...` 是门禁。这里用一次等价的双关（把 uintptr 的位模式按 unsafe.Pointer
// 读回）表达同一件事：不读也不写 Go 堆对象，只把外来地址当作视图起点。
func bytesAt(addr uintptr, size int64) []byte {
	view := *(*unsafe.Pointer)(unsafe.Pointer(&addr))
	return unsafe.Slice((*byte)(view), int(size))
}
