## 繁體中文

- 網路丟包或頻寬不足時，遠端畫面能持續更新，減少長時間停住。
- 降低串流時的記憶體用量，連線結束後釋放空閒記憶體。
- 待機的被控端會偵測網路變更並自動重新上線；斷線重連會等待網路恢復。

請更新被控端並重新連線；檢視端建議一併更新，也可與前一版互相連線。網路跟不上時會降低更新率並等待畫面送達，單張畫面的延遲可能比前一版高。低頻寬時可在設定調高 GOP，減少完整畫面佔用的流量。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

在 macOS 以模擬網路測試：1% 丟包時由 0.4 FPS 提升至 19.3 FPS，3 Mbps 時由沒有畫面提升至 6.3 FPS。同一台 Mac 實際連線測得 20 FPS，被控端記憶體尖峰由約 130 MB 降至 74～84 MB；數字會因畫面內容與解析度而異。尚未在 Windows 實機、實際 Wi-Fi 切換、休眠喚醒及跨網路環境驗證。詳見[完整量測與限制](https://github.com/VaderChen/YourDesk/blob/1.26.1224-build-2345/docs/STREAM-STABILITY-MEMORY-2026-12-24.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- The remote screen keeps updating through packet loss and low bandwidth, with fewer long freezes.
- Streaming uses less memory, and idle memory is released when a session ends.
- A waiting host detects network changes and comes back online by itself. Reconnection waits for the network to return.

Update the host, then reconnect. We recommend updating the viewer too, though either side works with the previous version. When the network cannot keep up, the frame rate drops and frames wait to be delivered, so a single frame can take longer to arrive than before. On slow connections, a higher GOP in Settings reduces the bandwidth used by full frames.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

In simulated-network tests on macOS, the frame rate with 1% packet loss rose from 0.4 to 19.3 FPS, and a 3 Mbps link went from no picture to 6.3 FPS. A real session on one Mac ran at 20 FPS, with peak host memory down from about 130 MB to 74–84 MB; results vary with content and resolution. Windows hardware, real Wi-Fi switching, sleep/wake and connections across networks remain unverified. See the [full measurements and limits (Traditional Chinese)](https://github.com/VaderChen/YourDesk/blob/1.26.1224-build-2345/docs/STREAM-STABILITY-MEMORY-2026-12-24.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- パケットロスや帯域不足があってもリモート画面の更新を続け、長時間止まりにくくなりました。
- ストリーミング中のメモリ使用量を減らし、接続終了後に空きメモリを解放します。
- 待機中の接続先はネットワークの変化を検出して自動的にオンラインへ戻り、再接続時は回線の復旧を待ちます。

接続先を更新してから再接続してください。表示側の更新も推奨しますが、どちらか一方が前のバージョンでも接続できます。回線が追いつかない場合は更新頻度を下げて画面の到着を待つため、1 枚あたりの遅延が前のバージョンより長くなることがあります。低速回線では設定で GOP を大きくすると、全体画面の送信に使う通信量を減らせます。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

macOS の模擬ネットワーク試験では、パケットロス 1% で 0.4 FPS から 19.3 FPS に、3 Mbps では画面が出ない状態から 6.3 FPS に改善しました。同じ Mac 上の実接続では 20 FPS で動作し、接続先のメモリ使用量のピークは約 130 MB から 74～84 MB に下がりました。数値は画面の内容と解像度によって変わります。Windows 実機、実際の Wi-Fi 切り替え、スリープ復帰、異なるネットワーク間での検証は未実施です。詳細は[測定結果と制限（繁体字中国語）](https://github.com/VaderChen/YourDesk/blob/1.26.1224-build-2345/docs/STREAM-STABILITY-MEMORY-2026-12-24.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 패킷 손실이나 대역폭 부족이 있어도 원격 화면이 계속 갱신되며, 오래 멈추는 일이 줄었습니다.
- 스트리밍 중 메모리 사용량을 줄이고, 연결이 끝나면 여유 메모리를 반환합니다.
- 대기 중인 호스트가 네트워크 변경을 감지해 자동으로 다시 온라인 상태가 되며, 재연결 시 네트워크가 복구될 때까지 기다립니다.

호스트를 업데이트한 다음 다시 연결하세요. 뷰어도 함께 업데이트하는 것이 좋지만, 한쪽이 이전 버전이어도 연결할 수 있습니다. 네트워크가 따라가지 못하면 갱신 빈도를 낮추고 화면이 도착할 때까지 기다리므로, 한 화면의 지연이 이전 버전보다 길어질 수 있습니다. 느린 연결에서는 설정에서 GOP를 높이면 전체 화면 전송에 쓰이는 데이터를 줄일 수 있습니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

macOS의 모의 네트워크 테스트에서 패킷 손실 1%일 때 0.4 FPS에서 19.3 FPS로, 3 Mbps에서는 화면이 나오지 않던 상태에서 6.3 FPS로 개선되었습니다. 같은 Mac에서 실제로 연결했을 때 20 FPS로 동작했고, 호스트의 최대 메모리 사용량은 약 130 MB에서 74~84 MB로 줄었습니다. 수치는 화면 내용과 해상도에 따라 달라집니다. Windows 실기기, 실제 Wi-Fi 전환, 절전 복귀, 서로 다른 네트워크 간 연결은 아직 검증하지 않았습니다. 자세한 내용은 [전체 측정값과 제한 사항(번체 중국어)](https://github.com/VaderChen/YourDesk/blob/1.26.1224-build-2345/docs/STREAM-STABILITY-MEMORY-2026-12-24.md)을 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
