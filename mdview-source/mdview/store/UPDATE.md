# Quick MD preview を更新する

既存の [Partner Center 製品概要](https://partner.microsoft.com/ja-jp/dashboard/products/9NC0W91KM5KJ/overview) から作業を始めます。初回リリースの審査やインストールは [Store版の引き継ぎ手順](README.md) を参照してください。

## 1. コードを変更して確認する

1. リポジトリのクローンを開き、`git status --short --branch` で作業中の変更を確認します。`main` に手元の変更がなければ、`git pull --ff-only` で最新にします。
2. `mdview-source/mdview` のソースを変更します。変更箇所の動作を確認し、`go test ./...` で Go のコンパイルと検査を行います。表示や保存は Linux・WSL の `go run .` でも確認できます。Windows の既定アプリやスペースキー連携は、動かせる Windows 環境か Store 署名済みの版で確認します。
3. 提出に使うコードをコミットし、`git rev-parse --short HEAD` でコミットを控えます。

### 任意のコードレビュー

Claude Code が使える PC では、`mdview-source/mdview` から読み取り用のレビューを実行できます。`$base` には、今回の修正を始める前のコミットを指定します。

```powershell
$base = '<修正前のコミットSHA>'
$diff = git diff --no-ext-diff $base -- '*.go' 'web/index.html'
$newFiles = git ls-files --others --exclude-standard -- '*.go' 'web/index.html'
$prompt = '標準入力の差分と、一覧にある未追跡の新規ファイルを確認してください。Windows での起動、Markdown の読み書き、ファイル選択、通知領域、スペースキーを重点に、根拠のある指摘を重要度・ファイル名と行番号・理由とともに日本語で返してください。'
@('差分:', $diff, '未追跡の新規ソースファイル:', $newFiles) |
  claude -p $prompt --permission-mode plan --tools 'Read,Glob,Grep' --disallowedTools 'mcp__*'
```

PowerShell で `claude` が見つからず `$env:USERPROFILE\.local\bin\claude.exe` がある場合は、`claude` の代わりに `& "$env:USERPROFILE\.local\bin\claude.exe"` を使えます。CLI にはログインが必要です。入力した差分や読み込ませたコードは Anthropic に送信されるので、送信してよい内容を確認してから実行します。[Claude Code の CLI リファレンス](https://code.claude.com/docs/en/cli-reference)

## 2. 更新用の MSIX を作る

1. [パッケージの管理](https://partner.microsoft.com/ja-jp/dashboard/apps/9NC0W91KM5KJ/managepackages) で使用済みのバージョンを確認します。新しい版はそれより大きくし、4桁目は `0` にします。初回の `1.0.0.0` からの例は `1.0.1.0` です。
   表示名を変更する更新では、MSIX をアップロードする前に、既存製品の「製品管理」→「アプリ名の管理」で新しい表示名を予約します。パッケージ ID と発行元は既存製品の値を使います。 [Microsoft の改名手順](https://learn.microsoft.com/windows/apps/publish/partner-center/msix/manage-app-name-reservations)
2. [MSIX の作り方](README.md#msix-を作る)に沿って、既存製品のパッケージ ID、発行元 ID、発行元の表示名を指定し、`Build-MSIX.ps1` を実行します。
3. MSIX を MakeAppx で展開し、`AppxManifest.xml` のパッケージ名、発行元、バージョン、アーキテクチャ `x64` を確認します。アップロードするファイルの SHA-256 は `Get-FileHash -LiteralPath <MSIXのパス> -Algorithm SHA256` で確認できます。

[Microsoft Store のパッケージ要件](https://learn.microsoft.com/windows/apps/publish/publish-your-app/app-package-requirements?pivots=store-installer-msix)

## 3. 同じ製品に更新を提出する

1. [製品概要](https://partner.microsoft.com/ja-jp/dashboard/products/9NC0W91KM5KJ/overview) の「製品のリリース」から更新を開始します。途中の下書きがあれば開きます。認定中はその申請の結果を確認します。
2. アプリを更新した場合は「パッケージ」で新しい MSIX を添付し、Windows Desktop 対象で `Validated` と表示されることを確認して保存します。本人限定のパッケージ フライトで動作を確認した場合は、通常の申請の「パッケージ」でそのフライトをコピー元に選び、確認済みの MSIX を追加できます。掲載文や画像だけの更新は、既存パッケージで提出できます。 [1.0.10.0 の公開記録](README.md#10100-の修正と公開)
3. 表示名を変更する場合は、Store 登録情報の「製品名」で予約済みの新しい名前を選びます。表示や機能が変わった場合は、掲載文・スクリーンショット・審査用テスト手順を更新します。データの取り扱いが変わった場合は [公開用 HTML](privacy-policy.html) と公開ページにも反映します。年齢区分や制限付き機能の用途が変わった場合は、それぞれの申告内容を更新します。
4. 「価格と提供の状況」で、対象者、市場、価格、検索表示を確認します。`1.0.8.0` は **Public audience**、既存の240市場、無料、検索表示ありで公開しました。Microsoft Store では、一般公開で提出した製品を後続の提出で本人限定に戻せません。 [公開範囲の設定](https://learn.microsoft.com/windows/apps/publish/publish-your-app/msix/visibility-options)
5. 日本語と英語（米国）の掲載が両方とも「完了」で、登録済みのプライバシーポリシー URL が維持されていることを確認します。「送信して認定を受ける」を押し、製品概要で「認定中」を確認します。 [1.0.7.0 の公開内容](README.md#1070-の公開内容)

### 送信ボタンが有効にならない場合

1. 数値の提出 ID を控えます。パッケージの検証、日英両方の掲載、価格と提供の状況、制限付き機能の説明が保存されているか確認し、製品概要を再読み込みします。検証応答を確認できる場合は、エラーコードと `pendingUpdate.status` を控えます。
2. 無効状態が続く場合は、Microsoft サポートに提出 ID と相関 ID を伝えて調査を依頼できます。下書きを作り直す場合は、削除前に日英の掲載文・更新内容・キーワード・画像とキャプション、公開範囲・価格・公開時期、プライバシーポリシー URL、年齢区分、制限付き機能の説明、MSIX とその SHA-256 を控えます。 [Windows 開発者サポートの窓口](https://learn.microsoft.com/en-us/windows/apps/develop/support#partner-center-and-store-support)
3. 対象が下書きであることを確認してから削除し、公開済みの版から「更新の開始」で新規作成します。表示上の提出番号が再利用されることがあるため、控えた提出 ID と照合します。
4. 同じ MSIX を添付してみます。受理されたらそのパッケージを保存します。既に使用済みなどの理由で再利用できない場合は、「パッケージの管理」で使用済みバージョンを調べ、より大きいバージョンで再ビルドします。
5. 控えた内容を復元し、両言語の掲載と公開設定を確認します。製品概要を再読み込みし、送信ボタンが有効になったことを確認します。`1.0.7.0` はこの手順で元の MSIX を再利用して提出できました。

### 1.0.7.0 の日英掲載情報

「プライバシーポリシーとサポート情報」には日英併記のページを登録済みです。次の提出でもリンクを開いて確認します。 [プライバシーポリシー](https://wonder-lab.work/md-dark-preview/privacy-policy.html) · [Microsoft の設定手順](https://learn.microsoft.com/en-us/windows/apps/publish/publish-your-app/msix/support-info)

パッケージは `ja-JP` と `en-US` を宣言しています。機能や画面が変わった場合は、日英の説明・更新内容・スクリーンショットを確認します。 [Microsoft の掲載言語の手順](https://learn.microsoft.com/en-us/windows/apps/publish/publish-your-app/msix/add-and-edit-store-listing-info)

**日本語の更新内容**

Windows の表示言語に合わせて、日本語または英語で表示できるようになりました。設定から個別に切り替えられます。ヘルプの「Quick MD preview について」から、日英併記のプライバシーポリシーを開けます。

**English (United States) の掲載文**

Quick MD preview is a free Markdown viewer and editor for Windows 11. Read a document, edit its source, or see both side by side. It supports tables of contents, syntax highlighting, and Mermaid diagrams.

Enable file-selection previews to open selected Markdown files from the desktop or File Explorer with Space or your chosen shortcut. English and Japanese are available in Settings.

**English (United States) の更新内容**

Quick MD preview now supports English and Japanese. It uses Japanese when Windows is set to Japanese and English otherwise. You can choose either language in Settings. The bilingual privacy policy is available from Help > About Quick MD preview.

英語の短い説明は `Preview and edit Markdown, side by side or in separate views.`、画像キャプションは `Edit Markdown and see the rendered preview side by side.` です。検索用キーワードは `markdown viewer`、`markdown previewer`、`mermaid diagram markdown`、`quick markdown reader`、`md file viewer` です。

[Microsoft Store の更新提出手順](https://learn.microsoft.com/windows/apps/publish/publish-your-app/msix/publish-update-to-your-app-on-store)

## 4. 配布された版を確認する

1. 認定後、Store に本人のアカウントでサインインした PC で更新を適用します。旧版が動いていると更新が保留されることがあります。文書を保存し、通知領域のアイコンの「終了」で常駐を終了してから、対象アプリの Store ページで更新します。Windows PowerShell では次のコマンドで、インストール済みのバージョンと Store 署名を確認できます。

   ```powershell
   Get-AppxPackage -Name 'wonderlab.MDDarkPreview' | Select-Object Name, Version, SignatureKind
   ```

   Partner Center が公開済みでも、この PC の Store に更新が届くまで時間がかかる場合があります。製品ページに「再試行」が表示されたら対象アプリを再試行し、実機テストの前に上のコマンドで対象バージョンと `SignatureKind` が `Store` であることを確認します。

2. 更新した機能に加え、既存の設定が残っていることと、[Windows実機の確認項目](README.md#windows実機の確認)を確認します。実機で不具合が出た場合に備えて、ソースのコミット、パッケージのバージョンと SHA-256、審査結果、Windows のビルド番号とテスト結果を控えます。 [1.0.10.0 の実機確認結果](README.md#10100-の実機確認結果)
3. 審査で差し戻されたらレポートの指摘を修正し、新しいバージョンのパッケージを提出します。配布済みの不具合で以前のコードに戻す場合も、そのコードをより大きいパッケージバージョンで作り直して提出します。[審査エラーの対処](https://learn.microsoft.com/windows/apps/publish/fix-submission-failures)
