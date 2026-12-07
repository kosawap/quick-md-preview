//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	pCoUninit           = ole32.NewProc("CoUninitialize")
	pShellItemFromPath  = shell32.NewProc("SHCreateItemFromParsingName")
	clsidFileOpenDialog = guid{0xdc1c5a9c, 0xe88a, 0x4dde, [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	clsidFileSaveDialog = guid{0xc0b4e2f3, 0xba21, 0x4773, [8]byte{0x8d, 0xba, 0x33, 0x5e, 0xc9, 0x46, 0xeb, 0x8b}}
	iidIFileDialog      = guid{0x42f85136, 0xdb7e, 0x439c, [8]byte{0x85, 0xf1, 0xe4, 0x07, 0x5d, 0x13, 0x5f, 0xc8}}
	iidIShellItem       = guid{0x43826d1e, 0xe718, 0x42ee, [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
)

// IModalWindow::Show and the IFileDialog vtable slots from the Windows SDK.
const (
	dialogShow                = 3
	dialogSetFileTypes        = 4
	dialogSetOptions          = 9
	dialogGetOptions          = 10
	dialogSetFolder           = 12
	dialogSetFileName         = 15
	dialogGetResult           = 20
	dialogSetDefaultExtension = 22
	shellItemGetDisplayName   = 5

	fosOverwritePrompt = 0x0002
	fosNoChangeDir     = 0x0008
	fosForceFilesystem = 0x0040
	fosPathMustExist   = 0x0800
	fosFileMustExist   = 0x1000
	dialogCancelled    = 0x800704c7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
)

type dialogFilter struct {
	label   *uint16
	pattern *uint16
}

func checkDialogResult(result uintptr, operation string) error {
	if int32(result) < 0 {
		return fmt.Errorf("%s (0x%08X)", operation, uint32(result))
	}
	return nil
}

func pickFile(req pickRequest) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Own the native modal window with the viewer that initiated the request.
	// Refuse to lock another window if the user switched away in the meantime.
	owner, _, _ := pGetFg.Call()
	title := strings.TrimPrefix(req.WindowTitle, "● ")
	if owner == 0 || !isBrowserWindow(owner) ||
		(title != friendlyName && !strings.HasSuffix(title, " - "+friendlyName)) {
		return "", errors.New(appText("プレビューを前面にして、もう一度ファイルを選択してください", "Bring Quick MD preview to the foreground, then try selecting the file again."))
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for {
		current, _, _ := pGetFg.Call()
		if current != owner || time.Now().After(deadline) {
			return "", errors.New(appText("プレビューを前面にして、もう一度ファイルを選択してください", "Bring Quick MD preview to the foreground, then try selecting the file again."))
		}
		if windowTitle(owner) == req.WindowTitle {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	status, _, _ := pCoInit.Call(0, 0x2) // COINIT_APARTMENTTHREADED
	if err := checkDialogResult(status, appText("ファイル選択を初期化できませんでした", "Could not initialize the file dialog")); err != nil {
		return "", err
	}
	defer pCoUninit.Call()
	class := &clsidFileOpenDialog
	if req.Save {
		class = &clsidFileSaveDialog
	}
	var dialog uintptr
	status, _, _ = pCoCreate.Call(uintptr(unsafe.Pointer(class)), 0, 1, /* CLSCTX_INPROC_SERVER */
		uintptr(unsafe.Pointer(&iidIFileDialog)), uintptr(unsafe.Pointer(&dialog)))
	if err := checkDialogResult(status, appText("ファイル選択を作成できませんでした", "Could not create the file dialog")); err != nil {
		return "", err
	}
	defer release(dialog)

	filters := []dialogFilter{
		{syscall.StringToUTF16Ptr(appText("Markdown / テキスト", "Markdown / Text")), syscall.StringToUTF16Ptr("*.md;*.markdown;*.mdown;*.mkd;*.txt")},
		{syscall.StringToUTF16Ptr(appText("すべてのファイル", "All Files")), syscall.StringToUTF16Ptr("*.*")},
	}
	defer runtime.KeepAlive(filters)
	if err := checkDialogResult(vcall(dialog, dialogSetFileTypes, uintptr(len(filters)), uintptr(unsafe.Pointer(&filters[0]))),
		appText("ファイルの種類を設定できませんでした", "Could not set the file types")); err != nil {
		return "", err
	}
	var options uint32
	if err := checkDialogResult(vcall(dialog, dialogGetOptions, uintptr(unsafe.Pointer(&options))),
		appText("選択画面の設定を取得できませんでした", "Could not read the file dialog options")); err != nil {
		return "", err
	}
	options |= fosNoChangeDir | fosForceFilesystem | fosPathMustExist
	if req.Save {
		options |= fosOverwritePrompt
	} else {
		options |= fosFileMustExist
	}
	if err := checkDialogResult(vcall(dialog, dialogSetOptions, uintptr(options)), appText("選択画面を設定できませんでした", "Could not set the file dialog options")); err != nil {
		return "", err
	}
	if req.Save {
		if err := configureSaveDialog(dialog, req); err != nil {
			return "", err
		}
	}

	if foreground, _, _ := pGetFg.Call(); foreground != owner {
		return "", errors.New(appText("プレビューを前面にして、もう一度ファイルを選択してください", "Bring Quick MD preview to the foreground, then try selecting the file again."))
	}
	result := vcall(dialog, dialogShow, owner)
	if uint32(result) == dialogCancelled {
		return "", nil
	}
	if err := checkDialogResult(result, appText("ファイル選択を表示できませんでした", "Could not show the file dialog")); err != nil {
		return "", err
	}
	var item uintptr
	if err := checkDialogResult(vcall(dialog, dialogGetResult, uintptr(unsafe.Pointer(&item))), appText("ファイル選択の結果を取得できませんでした", "Could not get the selected file")); err != nil {
		return "", err
	}
	defer release(item)
	var path uintptr
	if err := checkDialogResult(vcall(item, shellItemGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&path))),
		appText("ファイルのパスを取得できませんでした", "Could not get the file path")); err != nil {
		return "", err
	}
	defer pCoTaskMemFree.Call(path)
	return ptrString(path), nil
}

func configureSaveDialog(dialog uintptr, req pickRequest) error {
	name := req.Name
	if req.Path != "" {
		name = filepath.Base(req.Path)
		folder, err := syscall.UTF16PtrFromString(filepath.Dir(req.Path))
		if err == nil {
			var item uintptr
			result, _, _ := pShellItemFromPath.Call(uintptr(unsafe.Pointer(folder)), 0, uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&item)))
			if result == 0 && item != 0 {
				vcall(dialog, dialogSetFolder, item)
				release(item)
			}
		}
	}
	if name == "" {
		name = "untitled.md"
	}
	filename, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return errors.New(appText("保存するファイル名が正しくありません", "Invalid file name."))
	}
	if err := checkDialogResult(vcall(dialog, dialogSetFileName, uintptr(unsafe.Pointer(filename))), appText("ファイル名を設定できませんでした", "Could not set the file name")); err != nil {
		return err
	}
	ext := syscall.StringToUTF16Ptr("md")
	return checkDialogResult(vcall(dialog, dialogSetDefaultExtension, uintptr(unsafe.Pointer(ext))), appText("ファイルの拡張子を設定できませんでした", "Could not set the file extension"))
}
