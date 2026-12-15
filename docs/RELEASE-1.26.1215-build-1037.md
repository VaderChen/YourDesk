## 繁體中文

- 被控端忙碌時會暫時降低畫面擷取頻率，優先處理鍵鼠。請更新兩端桌面版後重新連線。
- 增加短時間可排隊的按鍵與滑鼠事件，維持按下、拖曳與放開順序。負載降低後會自動恢復原本的畫面擷取設定。
- 剪貼簿確認訊息優先傳送。若貼上等待期間連續一個檢查週期（5 秒）沒有進度，程式會略過該次貼上，讓後續鍵鼠操作繼續。背景同步仍可完成，請等同步完成後再貼上一次。
- Windows 會延長重試開啟剪貼簿的時間。若等待期間已複製新內容，會保留新內容。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

已通過 Go 競態檢查、本機 WebRTC 測試及模擬負載測試，涵蓋輸入積壓、剪貼簿確認遺失與延遲。尚未在兩台高負載實機或 Windows 實機驗證。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務及 WinPE 仍屬實驗性。

## English

- When the host is busy, it temporarily captures fewer frames to prioritize mouse and keyboard input. Update both desktop apps and reconnect.
- The host can queue longer bursts of input while keeping presses, drags and releases in order. Capture returns to the configured rate when the backlog clears.
- Clipboard confirmations get priority. If a five-second check interval passes without progress, the app skips that paste and resumes queued input. Background sync can finish. Paste again once it does.
- Windows retries longer when another app holds the clipboard and preserves content copied while waiting.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

Go race checks, local WebRTC tests and simulated input backlogs, missing clipboard confirmations and late replies passed. Testing on two busy physical machines and on Windows hardware is still pending. The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- 接続先の負荷が高いときは画面の取得頻度を一時的に下げ、マウスとキーボードの入力を優先します。両側のデスクトップ版を更新して再接続してください。
- 一度に受け付けられる入力を増やし、キーやボタンを押す、ドラッグする、離すという順序を保ちます。滞留が解消すると元の画面取得設定に戻ります。
- クリップボードの確認応答を優先します。5 秒間の確認区間に進捗がなければ、その貼り付けを見送り、後続の入力を再開します。バックグラウンド同期の完了後にもう一度貼り付けてください。
- Windows ではクリップボードが使用中の場合の再試行時間を延ばし、待機中にコピーした新しい内容を保護します。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

Go の競合検査、ローカル WebRTC、入力滞留とクリップボード応答の欠落・遅延を模擬したテストに合格しました。高負荷の実機 2 台および Windows 実機での確認は未実施です。スマートフォンはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 호스트 부하가 높을 때 화면 캡처 빈도를 일시적으로 낮춰 마우스와 키보드 입력을 우선 처리합니다. 양쪽 데스크톱 앱을 업데이트한 후 다시 연결하세요.
- 입력을 한꺼번에 더 많이 받아도 누르기, 끌기, 놓기 순서를 유지합니다. 대기 중인 입력을 처리하면 원래 화면 캡처 설정으로 돌아갑니다.
- 클립보드 확인 응답을 우선 전송합니다. 5초의 확인 주기 동안 진행이 없으면 해당 붙여넣기를 건너뛰고 대기 중인 입력을 처리합니다. 백그라운드 동기화가 완료되면 다시 붙여넣으세요.
- Windows에서 다른 앱이 클립보드를 사용 중이면 더 오래 재시도하며, 기다리는 동안 복사한 새 내용을 보존합니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

Go 경쟁 상태 검사, 로컬 WebRTC 테스트, 입력 적체와 클립보드 응답 누락 및 지연을 모의한 테스트를 통과했습니다. 부하가 높은 실제 기기 두 대와 Windows 실기기에서는 아직 검증하지 않았습니다. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
