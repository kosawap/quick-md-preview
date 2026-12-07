# Quick MD preview

[日本語](#日本語)

Quick MD preview is a free Markdown viewer and editor for Windows 11. It stays in the notification area so you can preview a selected Markdown file from the desktop or File Explorer. Use the tray menu to open Settings or quit the app.

<a href="https://apps.microsoft.com/detail/9NC0W91KM5KJ?referrer=appbadge&amp;mode=full"><img src="https://get.microsoft.com/images/en-us%20dark.svg" width="200" alt="Get Quick MD preview from Microsoft Store"></a>

## Features

- View, edit, or use a split view. Open the table of contents with the panel button to the left of the File menu. Markdown tables, syntax highlighting, and Mermaid diagrams are supported.
- Open each Markdown file in its own window. Reopening the same file brings its existing window to the front. Press `Ctrl+N` for a new window. A `●` in the title shows unsaved changes.
- Press `Ctrl+Shift+V` to switch between Edit and Preview. Enable file-selection previews in **File → Settings** to use `Space` on a selected Markdown file. You can change both shortcuts in Settings.
- Choose a dark, light, or system theme, a startup view, and English, Japanese, or your Windows display language. The defaults are the dark theme and Preview. The app reads and writes UTF-8, CP932, and UTF-16.
- Open a file from an empty window or from **File → Open** (`Ctrl+O`). Use **Save** or `Ctrl+S` to save the current file or choose a destination for a new document. Use **File → Save As** (`Ctrl+Shift+S`) to choose a different destination. The **Help** menu lists shortcuts, the version, and the Store link.

Starting with version 1.0.8.0, `Space` opens the selected file in a regular app window. You can switch to Edit or Split in the same window.

## Build from source

Use Go 1.24.7 or later on Windows x64.

```powershell
git clone https://github.com/kosawap/quick-md-preview.git
Set-Location .\quick-md-preview\mdview-source\mdview
go test ./...
go build -trimpath -ldflags '-s -w -H windowsgui' -o "$env:TEMP\MDDarkPreview.exe" .
```

On Linux or WSL, run `go run .` from the same source directory and open the printed local URL to check the viewer and file handling. Windows integration is tested with the Store-signed build.

For packaging and release instructions, see the [Microsoft Store guide](mdview-source/mdview/store/README.md) and the [update guide](mdview-source/mdview/store/UPDATE.md) in Japanese.

## Source layout

| File | Purpose |
| --- | --- |
| [main.go](mdview-source/mdview/main.go) | Local server, file I/O, and automatic reload |
| [web/index.html](mdview-source/mdview/web/index.html) | Markdown editor, preview, and settings |
| [platform_windows.go](mdview-source/mdview/platform_windows.go) | Browser launch, file associations, and Windows text encoding |
| [picker_windows.go](mdview-source/mdview/picker_windows.go) and [save.go](mdview-source/mdview/save.go) | Windows file picker and saving |
| [space_windows.go](mdview-source/mdview/space_windows.go) and [shellsel_windows.go](mdview-source/mdview/shellsel_windows.go) | Preview shortcut and file selection on the desktop and in File Explorer |
| [tray_windows.go](mdview-source/mdview/tray_windows.go) and [state.go](mdview-source/mdview/state.go) | Notification area and persistent settings |
| [store/](mdview-source/mdview/store/) | MSIX build script, listing materials, and privacy policy |

## 日本語

Markdown を表示・編集する Windows 11 アプリです。起動すると通知領域に常駐します。「設定」でスペースキー連携をオンにすると、デスクトップやエクスプローラーで選んだ Markdown をプレビューできます。通知領域のアイコンから設定を開いたり、常駐を終了したりできます。

初回はダークテーマとプレビュー表示で開きます。「設定」からテーマ、表示言語（日本語・英語・システム連動）、起動時やファイルを開いたときの表示モードを選べます。UTF-8、CP932、UTF-16の読み書きに対応しています。

Markdown ファイルは1ファイルにつき1ウィンドウで開きます。同じファイルを開き直すと既存のウィンドウが前面に戻ります。Ctrl+N で新規ウィンドウを開き、未保存の変更はタイトルの ● で確認できます。

「ファイル」メニューの左にあるボタンで目次を開閉できます。ウィンドウを開いたときは閉じています。編集とプレビューの切り替えは初期設定で Ctrl+Shift+V です。デスクトップやエクスプローラーで選択したファイルのプレビューは初期設定で Space です。1.0.8.0 からは Space で通常ウィンドウがプレビュー表示で開き、同じウィンドウ内で編集や分割に切り替えられます。割り当ては「ファイル」→「設定」で変更できます。

空のウィンドウの「ファイルを開く」か、「ファイル」→「開く」（Ctrl+O）でファイルを選びます。「保存」と Ctrl+S は、既存のファイルをそのまま保存し、新規文書では保存先を開きます。別の名前や場所を指定する場合は「ファイル」→「名前を付けて保存」（Ctrl+Shift+S）を使います。「ヘルプ」からショートカット一覧と、バージョンや Microsoft Store のリンクを確認できます。

### インストールとビルド

Windows 11 では Microsoft Store からインストールできます。 [Quick MD preview を入手](https://apps.microsoft.com/detail/9NC0W91KM5KJ?referrer=appbadge&mode=full)

1. GitHub の `kosawap/quick-md-preview` をクローンし、`main` の最新コミットを取得します。
2. **審査の確認・Store版のインストール・次の提出**は、[Store版の引き継ぎ手順](mdview-source/mdview/store/README.md)から始めます。最新の審査結果は [Partner Center の製品概要](https://partner.microsoft.com/ja-jp/dashboard/products/9NC0W91KM5KJ/overview)で確認できます。
3. **ソースを編集・ビルドする**場合は、Go 1.24.7 以上を用意して、[ビルドコマンド](#build-from-source)を実行します。
4. **公開済みのアプリを更新する**場合は、[次回更新の手順](mdview-source/mdview/store/UPDATE.md)を使います。

Store向けは Windows x64 でビルドします。Windows 固有機能は Store 署名済みの版で確認しました。表示や保存の開発確認には、Linux・WSL でソースのディレクトリから `go run .` を実行し、出力されたローカル URL をブラウザーで開けます。 [1.0.8.0 の実機確認結果](mdview-source/mdview/store/README.md#1080-の実機確認結果)

### 主なファイル

| ファイル | 内容 |
| --- | --- |
| [main.go](mdview-source/mdview/main.go) | ローカルサーバー、ファイル読み書き、自動再読み込み |
| [web/index.html](mdview-source/mdview/web/index.html) | Markdownの編集・プレビュー画面と設定 |
| [platform_windows.go](mdview-source/mdview/platform_windows.go) | ブラウザー起動、関連付け、Windows の文字コード処理 |
| [picker_windows.go](mdview-source/mdview/picker_windows.go)・[save.go](mdview-source/mdview/save.go) | Windows のファイル選択画面と保存処理 |
| [space_windows.go](mdview-source/mdview/space_windows.go)・[shellsel_windows.go](mdview-source/mdview/shellsel_windows.go) | スペースキー連携とデスクトップ・エクスプローラーのファイル選択 |
| [tray_windows.go](mdview-source/mdview/tray_windows.go)・[state.go](mdview-source/mdview/state.go) | 通知領域の常駐と設定の保存 |
| [store/](mdview-source/mdview/store/) | MSIX の作成スクリプト、掲載文、スクリーンショット、プライバシーポリシー |
