//go:build windows

package streamcapture

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	snapshotProcess       = 0x00000002
	processQueryInformation = 0x0400
	processVMRead         = 0x0010
	memCommit             = 0x1000
	pageNoAccess          = 0x01
	pageReadOnly          = 0x02
	pageReadWrite         = 0x04
	pageWriteCopy         = 0x08
	pageExecuteRead       = 0x20
	pageExecuteReadWrite  = 0x40
	pageExecuteWriteCopy  = 0x80
	pageGuard             = 0x100
	maxProcesses          = 8
	maxRegionBytes        = 16 << 20
	maxProcessScanBytes   = 256 << 20
	readChunkSize         = 1 << 20
	overlapSize           = 1024
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW = kernel32.NewProc("Process32FirstW")
	procProcess32NextW = kernel32.NewProc("Process32NextW")
	procOpenProcess = kernel32.NewProc("OpenProcess")
	procVirtualQueryEx = kernel32.NewProc("VirtualQueryEx")
	procReadProcessMemory = kernel32.NewProc("ReadProcessMemory")
	procCloseHandle = kernel32.NewProc("CloseHandle")
)

type processEntry32W struct {
	Size              uint32
	Usage             uint32
	ProcessID         uint32
	DefaultHeapID     uintptr
	ModuleID          uint32
	Threads           uint32
	ParentProcessID   uint32
	PriorityClassBase int32
	Flags             uint32
	ExeFile           [260]uint16
}

type memoryBasicInformation struct {
	BaseAddress       uintptr
	AllocationBase    uintptr
	AllocationProtect uint32
	PartitionID       uint16
	RegionSize        uintptr
	State             uint32
	Protect           uint32
	Type              uint32
}

// Capture scans only known Kuaishou Live Companion process names. The Windows
// application manifest requests administrator elevation before this code runs.
// This scanner does not inject code or write to the target process.
func Capture(ctx context.Context) (StreamInfo, error) {
	ticker := time.NewTicker(800 * time.Millisecond)
	defer ticker.Stop()
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				if lastErr != nil {
					return StreamInfo{}, fmt.Errorf("获取推流码超时（10秒）：%w", lastErr)
				}
				return StreamInfo{}, errors.New("获取推流码超时（10秒）：未发现有效 RTMP 地址，请确认直播伴侣已开播")
			}
			return StreamInfo{}, err
		}
		info, found, err := scanProcesses(ctx)
		// A scan that finishes after the deadline must not report a late success.
		if deadlineErr := ctx.Err(); deadlineErr != nil {
			if errors.Is(deadlineErr, context.DeadlineExceeded) {
				return StreamInfo{}, errors.New("获取推流码超时（10秒）：未在快手直播伴侣进程中发现有效 RTMP 地址")
			}
			return StreamInfo{}, deadlineErr
		}
		if found {
			return info, nil
		}
		if err != nil {
			lastErr = err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

// Watch continuously scans Kuaishou Live Companion memory and reports each
// distinct RTMP server/key pair. It exits when ctx is cancelled.
func Watch(ctx context.Context, onChange func(StreamInfo)) error {
	if onChange == nil { return errors.New("推流信息变化回调不能为空") }
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	seen := make(map[string]struct{})
	for {
		if err := ctx.Err(); err != nil { return err }
		candidates, _ := scanAllProcesses(ctx)
		for _, info := range candidates {
			identity := info.Server + "|" + info.Key
			if _, exists := seen[identity]; exists { continue }
			seen[identity] = struct{}{}
			onChange(info)
		}
		select {
		case <-ctx.Done(): return ctx.Err()
		case <-ticker.C:
		}
	}
}

func scanProcesses(ctx context.Context) (StreamInfo, bool, error) {
	candidates, err := scanAllProcesses(ctx)
	for _, candidate := range candidates {
		if hasAuthParameters(candidate.Key) { return candidate, true, nil }
	}
	if len(candidates) > 0 { return candidates[0], true, nil }
	return StreamInfo{}, false, err
}

func scanAllProcesses(ctx context.Context) ([]StreamInfo, error) {
	snapshot, _, callErr := procCreateToolhelp32Snapshot.Call(snapshotProcess, 0)
	if snapshot == ^uintptr(0) { return nil, fmt.Errorf("枚举 Windows 进程失败：%v", callErr) }
	defer procCloseHandle.Call(snapshot)
	entry := processEntry32W{Size: uint32(unsafe.Sizeof(processEntry32W{}))}
	ok, _, _ := procProcess32FirstW.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 { return nil, errors.New("读取 Windows 进程列表失败") }
	checked := 0
	var candidates []StreamInfo
	var lastErr error
	for {
		if err := ctx.Err(); err != nil { return candidates, err }
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if isKuaishouProcess(name) {
			checked++
			items, err := scanProcess(ctx, entry.ProcessID, name)
			candidates = append(candidates, items...)
			if err != nil { lastErr = err }
			if checked >= maxProcesses || len(candidates) >= maxProcesses*32 { break }
		}
		entry = processEntry32W{Size: uint32(unsafe.Sizeof(processEntry32W{}))}
		ok, _, _ = procProcess32NextW.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
		if ok == 0 { break }
	}
	return candidates, lastErr
}

func isKuaishouProcess(name string) bool {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".exe"))
	for _, keyword := range []string{"kwailive", "kuaishou", "快手直播伴侣"} {
		if strings.Contains(name, keyword) {
			return true
		}
	}
	return false
}

func scanProcess(ctx context.Context, pid uint32, processName string) ([]StreamInfo, error) {
	handle, _, callErr := procOpenProcess.Call(processQueryInformation|processVMRead, 0, uintptr(pid))
	if handle == 0 { return nil, fmt.Errorf("无法读取进程 %s（PID %d）：%v", processName, pid, callErr) }
	defer procCloseHandle.Call(handle)
	var address uintptr
	var scanned uintptr
	var candidates []StreamInfo
	for scanned < maxProcessScanBytes {
		if err := ctx.Err(); err != nil { return candidates, err }
		var mbi memoryBasicInformation
		result, _, _ := procVirtualQueryEx.Call(handle, address, uintptr(unsafe.Pointer(&mbi)), unsafe.Sizeof(mbi))
		if result == 0 { break }
		next := mbi.BaseAddress + mbi.RegionSize
		if next <= address { break }
		address = next
		if mbi.State != memCommit || mbi.RegionSize == 0 || mbi.Protect&pageGuard != 0 || !isReadableProtection(mbi.Protect) { continue }
		regionSize := mbi.RegionSize
		if regionSize > maxRegionBytes { regionSize = maxRegionBytes }
		if regionSize > maxProcessScanBytes-scanned { regionSize = maxProcessScanBytes-scanned }
		if regionSize == 0 { break }
		_, stop := scanRegion(ctx, handle, mbi.BaseAddress, regionSize, processName, &candidates)
		scanned += regionSize
		if stop { break }
	}
	return candidates, nil
}

func isReadableProtection(protect uint32) bool {
	switch protect & 0xff {
	case pageReadOnly, pageReadWrite, pageWriteCopy, pageExecuteRead, pageExecuteReadWrite, pageExecuteWriteCopy:
		return true
	default:
		return false
	}
}

func scanRegion(ctx context.Context, handle, base, size uintptr, processName string, candidates *[]StreamInfo) (StreamInfo, bool) {
	buffer := make([]byte, readChunkSize+overlapSize)
	var offset uintptr
	overlap := 0
	seen := make(map[string]struct{})
	for offset < size {
		if ctx.Err() != nil {
			return StreamInfo{}, false
		}
		toRead := uintptr(readChunkSize)
		if size-offset < toRead {
			toRead = size - offset
		}
		var bytesRead uintptr
		ok, _, _ := procReadProcessMemory.Call(
			handle,
			base+offset,
			uintptr(unsafe.Pointer(&buffer[overlap])),
			toRead,
			uintptr(unsafe.Pointer(&bytesRead)),
		)
		offset += toRead
		if ok == 0 || bytesRead == 0 {
			overlap = 0
			continue
		}
		total := overlap + int(bytesRead)
		for _, raw := range ExtractRTMPURLs(buffer[:total]) {
			info, valid := ParseRTMPURL(raw)
			if !valid {
				continue
			}
			identity := info.Server + "|" + info.Key
			if _, exists := seen[identity]; exists {
				continue
			}
			seen[identity] = struct{}{}
			info.Process = processName
			*candidates = append(*candidates, info)
			if len(*candidates) >= 32 {
				return StreamInfo{}, true
			}
		}
		if total > overlapSize {
			copy(buffer[:overlapSize], buffer[total-overlapSize:total])
			overlap = overlapSize
		} else {
			overlap = total
		}
	}
	return StreamInfo{}, false
}
