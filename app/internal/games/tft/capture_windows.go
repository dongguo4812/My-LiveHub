//go:build windows

package tft

import (
	"fmt"
	"image"
	_ "image/png"
	"sync/atomic"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var tftUser32 = syscall.NewLazyDLL("user32.dll")
var tftGetAsyncKeyState = tftUser32.NewProc("GetAsyncKeyState")
var tftSelectionActive atomic.Bool
func captureTFTScreen(ctx context.Context, region TFTCaptureRegion, path string) error {
	// CreateTemp leaves an empty file behind. Remove it before GDI+ saves the
	// PNG; saving over that pre-created file can produce an unreadable image
	// on some Windows/GDI+ combinations.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("准备 TFT 截图文件失败: %w", err)
	}
	script := "Add-Type -AssemblyName System.Drawing; $b=New-Object System.Drawing.Bitmap("+strconv.Itoa(region.Width)+","+strconv.Itoa(region.Height)+"); $g=[System.Drawing.Graphics]::FromImage($b); try { $g.CopyFromScreen("+strconv.Itoa(region.X)+","+strconv.Itoa(region.Y)+",0,0,$b.Size); $b.Save($args[0],[System.Drawing.Imaging.ImageFormat]::Png) } finally { $g.Dispose(); $b.Dispose() }"
	cmd:=exec.CommandContext(ctx,"powershell.exe","-NoProfile","-NonInteractive","-ExecutionPolicy","Bypass","-Command",script,path)
	if output,err:=cmd.CombinedOutput();err!=nil{return errors.New("TFT 屏幕截图失败: "+string(output)+": "+err.Error())}
	file, err := os.Open(path)
	if err != nil { return fmt.Errorf("TFT 截图文件未生成: %w", err) }
	config, _, decodeErr := image.DecodeConfig(file)
	_ = file.Close()
	if decodeErr != nil { return fmt.Errorf("TFT 截图文件不是有效 PNG: %w", decodeErr) }
	if config.Width != region.Width || config.Height != region.Height {
		return fmt.Errorf("TFT 截图尺寸异常: 实际 %dx%d，预期 %dx%d", config.Width, config.Height, region.Width, region.Height)
	}
	return nil
}
func captureTFTScreenSelectionWindows(ctx context.Context) (TFTCaptureRegion,string,error) {
 widthValue,_,_:=tftGetSystemMetrics.Call(0); heightValue,_,_:=tftGetSystemMetrics.Call(1)
 width,height:=int(widthValue),int(heightValue)
 if width<80 || height<80 || width>16384 || height>16384 { return TFTCaptureRegion{},"",errors.New("无法获取主显示器分辨率") }
 frozen,err:=os.CreateTemp("","my-livehub-tft-frozen-*.png"); if err!=nil{return TFTCaptureRegion{},"",err}
 frozenPath:=frozen.Name(); _=frozen.Close()
 if err:=captureTFTScreen(ctx,TFTCaptureRegion{X:0,Y:0,Width:width,Height:height},frozenPath);err!=nil{_ = os.Remove(frozenPath);return TFTCaptureRegion{},"",err}
 tftSelectionActive.Store(true)
 defer tftSelectionActive.Store(false)
 script:="$ErrorActionPreference='Stop'\r\nAdd-Type -AssemblyName System.Windows.Forms\r\nAdd-Type -AssemblyName System.Drawing\r\n$form=New-Object System.Windows.Forms.Form\r\n$form.FormBorderStyle=[System.Windows.Forms.FormBorderStyle]::None\r\n$form.WindowState=[System.Windows.Forms.FormWindowState]::Maximized\r\n$form.TopMost=$true; $form.ShowInTaskbar=$false; $form.KeyPreview=$true\r\n$form.Cursor=[System.Windows.Forms.Cursors]::Cross\r\n$form.StartPosition=[System.Windows.Forms.FormStartPosition]::Manual\r\n$form.Location=New-Object System.Drawing.Point(0,0)\r\n$form.ClientSize=New-Object System.Drawing.Size(@@W@@,@@H@@)\r\n$bitmap=[System.Drawing.Image]::FromFile('@@IMG@@')\r\n$form.BackgroundImage=$bitmap; $form.BackgroundImageLayout=[System.Windows.Forms.ImageLayout]::Stretch\r\n$script:origin=$null; $script:selection=$null\r\n$form.Add_MouseDown({ if ($_.Button -eq [System.Windows.Forms.MouseButtons]::Left) { $script:origin=$_.Location; $script:selection=New-Object System.Drawing.Rectangle($script:origin.X,$script:origin.Y,0,0) } })\r\n$form.Add_MouseMove({ if ($null -ne $script:origin -and $_.Button -eq [System.Windows.Forms.MouseButtons]::Left) { $x=[Math]::Min($script:origin.X,$_.X); $y=[Math]::Min($script:origin.Y,$_.Y); $ww=[Math]::Abs($_.X-$script:origin.X); $hh=[Math]::Abs($_.Y-$script:origin.Y); $script:selection=New-Object System.Drawing.Rectangle($x,$y,$ww,$hh); $form.Invalidate() } })\r\n$form.Add_Paint({ if ($null -ne $script:selection -and $script:selection.Width -gt 0 -and $script:selection.Height -gt 0) { $pen=New-Object System.Drawing.Pen([System.Drawing.Color]::Red,3); $_.Graphics.DrawRectangle($pen,$script:selection); $pen.Dispose(); $font=New-Object System.Drawing.Font('Microsoft YaHei',12); $_.Graphics.DrawString(('{0} x {1}' -f $script:selection.Width,$script:selection.Height),$font,[System.Drawing.Brushes]::White,$script:selection.X+6,$script:selection.Y+6); $font.Dispose() } })\r\n$form.Add_MouseUp({ if ($null -ne $script:selection -and $script:selection.Width -ge 5 -and $script:selection.Height -ge 5) { $form.Tag=('{0},{1},{2},{3}' -f $script:selection.X,$script:selection.Y,$script:selection.Width,$script:selection.Height); $form.Close() }; $script:origin=$null })\r\n$form.Add_KeyDown({ if ($_.KeyCode -eq [System.Windows.Forms.Keys]::Escape -or $_.KeyCode -eq [System.Windows.Forms.Keys]::F1) { $form.Tag=''; $form.Close() } })\r\n[void]$form.ShowDialog()\r\n$result=[string]$form.Tag; $form.BackgroundImage=$null; $bitmap.Dispose()\r\nif ([string]::IsNullOrWhiteSpace($result)) { exit 2 }\r\n[Console]::WriteLine($result)"
 script=strings.ReplaceAll(script,"@@W@@",strconv.Itoa(width)); script=strings.ReplaceAll(script,"@@H@@",strconv.Itoa(height))
 script=strings.ReplaceAll(script,"@@IMG@@",strings.ReplaceAll(frozenPath,"'","''"))
 sf,err:=os.CreateTemp("","my-livehub-tft-selector-*.ps1");if err!=nil{_ = os.Remove(frozenPath);return TFTCaptureRegion{},"",err}
 sp:=sf.Name();defer os.Remove(sp)
 if _,err=sf.WriteString(script);err!=nil{_ = sf.Close();_ = os.Remove(frozenPath);return TFTCaptureRegion{},"",err};if err=sf.Close();err!=nil{_ = os.Remove(frozenPath);return TFTCaptureRegion{},"",err}
 cmd:=exec.CommandContext(ctx,"powershell.exe","-STA","-NoProfile","-NonInteractive","-ExecutionPolicy","Bypass","-File",sp)
 output,err:=cmd.CombinedOutput()
 if err!=nil { if ctx.Err()!=nil{_ = os.Remove(frozenPath);return TFTCaptureRegion{},"",ctx.Err()};if ex,ok:=err.(*exec.ExitError);ok&&ex.ExitCode()==2{_ = os.Remove(frozenPath); return TFTCaptureRegion{},"",errors.New("已取消海克斯截图框选")};return TFTCaptureRegion{},"",fmt.Errorf("启动 TFT 框选窗口失败: %s: %w",strings.TrimSpace(string(output)),err) }
 parts:=strings.Split(strings.TrimSpace(string(output)),",");if len(parts)!=4{_ = os.Remove(frozenPath); return TFTCaptureRegion{},"",fmt.Errorf("无法读取框选区域: %s",strings.TrimSpace(string(output)))}
 vals:=make([]int,4);for i,p:=range parts{n,e:=strconv.Atoi(strings.TrimSpace(p));if e!=nil{_ = os.Remove(frozenPath);return TFTCaptureRegion{},"",e};vals[i]=n}
 region:=TFTCaptureRegion{X:vals[0],Y:vals[1],Width:vals[2],Height:vals[3]}
 if region.X<0||region.Y<0||region.X+region.Width>width||region.Y+region.Height>height{_ = os.Remove(frozenPath); return TFTCaptureRegion{},"",errors.New("框选区域超出屏幕范围")}
 return region,frozenPath,nil
}

func startTFTF1Hotkey(ctx context.Context, trigger func()) {
	go func(){ ticker:=time.NewTicker(60*time.Millisecond);defer ticker.Stop();pressed:=false
		for { select { case <-ctx.Done():return; case <-ticker.C:
			value,_,_:=tftGetAsyncKeyState.Call(uintptr(0x70));down:=value&0x8000!=0
			if down && !pressed && !tftSelectionActive.Load() { go trigger() };pressed=down
		} }
	}()
}

var tftGetSystemMetrics = tftUser32.NewProc("GetSystemMetrics")
var tftGetForegroundWindow = tftUser32.NewProc("GetForegroundWindow")
var tftShowWindow = tftUser32.NewProc("ShowWindow")
var tftSetForegroundWindow = tftUser32.NewProc("SetForegroundWindow")
var tftGetWindowThreadProcessID = tftUser32.NewProc("GetWindowThreadProcessId")

func captureTFTScreenPreview(ctx context.Context) ([]byte, int, int, error) {
	widthValue, _, _ := tftGetSystemMetrics.Call(0)
	heightValue, _, _ := tftGetSystemMetrics.Call(1)
	width, height := int(widthValue), int(heightValue)
	if width < 80 || height < 80 || width > 16384 || height > 16384 {
		return nil, 0, 0, errors.New("无法获取主显示器分辨率")
	}
	// Hide the active My-LiveHub window briefly so the preview contains the game
	// behind it rather than the TFT settings page itself.
	window, _, _ := tftGetForegroundWindow.Call()
	var foregroundPID uint32
	if window != 0 {
		tftGetWindowThreadProcessID.Call(window, uintptr(unsafe.Pointer(&foregroundPID)))
	}
	if window != 0 && foregroundPID == uint32(os.Getpid()) {
		tftShowWindow.Call(window, 0) // SW_HIDE
		defer func() {
			tftShowWindow.Call(window, 5) // SW_SHOW
			tftSetForegroundWindow.Call(window)
		}()
		time.Sleep(350 * time.Millisecond)
	}
	temp, err := os.CreateTemp("", "my-livehub-tft-preview-*.png")
	if err != nil { return nil, 0, 0, err }
	path := temp.Name()
	if err := temp.Close(); err != nil { _ = os.Remove(path); return nil, 0, 0, err }
	defer os.Remove(path)
	if err := captureTFTScreen(ctx, TFTCaptureRegion{X:0,Y:0,Width:width,Height:height}, path); err != nil {
		return nil, 0, 0, err
	}
	data, err := os.ReadFile(path)
	if err != nil { return nil, 0, 0, err }
	return data, width, height, nil
}
