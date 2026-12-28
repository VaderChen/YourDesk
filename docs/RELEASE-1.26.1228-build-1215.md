## 繁體中文

- 修正 macOS 連線視窗永久停住的問題：視窗縮到 Dock、被完全遮住或螢幕鎖定時，如果這台 Mac 經歷兩次睡眠與喚醒，視窗就不再有反應，只能強制結束。受影響的版本為 1.26.1225 build 0710 至 1.26.1228 build 0930。
- 繪圖引擎更新為 Ebitengine 2.9.11，一併取得引擎對 macOS 畫面同步的其他修正。
- 包含 [1.26.1228 build 0930](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1228-build-0930) 的所有修正：網路大量遺失封包時自動改走另一條可用的路徑，停住後重新連線也更快。從 1.26.1227 之前的版本更新時，請一併參考 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 說明中的兩項行為改變。

第一項修正只需要更新操作端的 Mac，也就是用來觀看遠端畫面的那一台；更新後請重新開啟連線視窗。被控端是前一版時仍可互相連線。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以上在 macOS 以模擬的喚醒通知測試，沒有讓電腦真正睡眠。原本每次都在第二次喚醒後停住，更新後 26 次都能恢復顯示，畫面更新時的 CPU 用量沒有增加。造成視窗停住的原因可能不只一種；更新後如果仍然發生，請回報當時的情況。Windows 版使用同一個引擎版本，只確認可以建置與封裝，沒有在實機測試。1.26.1228 build 0930 的網路路徑修正尚未在實際發生問題的網路上驗證，也尚未在實際切換 Wi-Fi 與拔除網路線的情況下驗證。詳見[睡眠喚醒後視窗卡死](https://github.com/VaderChen/YourDesk/blob/1.26.1228-build-1215/docs/VIEWER-REDRAW-2026-12-25.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Fixed the macOS session window freezing permanently. If the Mac went to sleep and woke twice while the window was minimized to the Dock, fully covered or behind the lock screen, the window stopped responding and had to be force quit. Versions 1.26.1225 build 0710 through 1.26.1228 build 0930 are affected.
- Updated the graphics engine to Ebitengine 2.9.11, which also brings its other macOS display synchronization fixes.
- Includes every fix in [1.26.1228 build 0930](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1228-build-0930): sessions move to another available path when the network loses many packets, and reconnecting after a freeze is faster. When updating from a version before 1.26.1227, also see the two behavior changes in the [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) notes.

The first fix only needs the viewer Mac updated, meaning the one you use to watch the remote screen. Reopen the session window after updating. It still works with a host on the previous version.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

These results come from tests on macOS with simulated wake notifications; the computer was not actually put to sleep. The window previously froze after the second wake every time. With this update it resumed in all 26 runs, and CPU use while the picture updates did not increase. A frozen window can have more than one cause, so if it still happens after updating, please report what you were doing. The Windows version uses the same engine version and was only confirmed to build and package, not tested on real hardware. The network path fix from 1.26.1228 build 0930 has not yet been verified on the real network where the problem occurred, or while switching Wi-Fi or unplugging a real network cable. Details (Traditional Chinese): [window freeze after sleep and wake](https://github.com/VaderChen/YourDesk/blob/1.26.1228-build-1215/docs/VIEWER-REDRAW-2026-12-25.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- macOS の接続ウインドウが完全に停止する問題を修正しました。ウインドウを Dock にしまっているとき、完全に隠れているとき、または画面のロック中に、その Mac がスリープと復帰を 2 回繰り返すと、ウインドウが応答しなくなり、強制終了が必要でした。対象は 1.26.1225 build 0710 から 1.26.1228 build 0930 までです。
- 描画エンジンを Ebitengine 2.9.11 に更新しました。macOS の画面同期に関するエンジン側のほかの修正も含まれます。
- [1.26.1228 build 0930](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1228-build-0930) のすべての修正を含みます。多くのパケットが失われたときに利用できる別の経路へ自動的に切り替え、停止後の再接続も速くなっています。1.26.1227 より前のバージョンから更新する場合は、[1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) のリリースノートにある 2 つの動作変更もご確認ください。

1 つ目の修正は、操作側の Mac（リモート画面を見るために使う側）だけの更新で有効です。更新後に接続ウインドウを開き直してください。接続先が前のバージョンでも接続できます。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以上は macOS で復帰通知を模擬したテストの結果で、実際にコンピューターをスリープさせてはいません。以前は毎回 2 回目の復帰後に停止しましたが、更新後は 26 回すべてで表示が再開し、画面更新中の CPU 使用率も増えていません。ウインドウが停止する原因は 1 つとは限りません。更新後も発生する場合は、そのときの状況をお知らせください。Windows 版は同じバージョンのエンジンを使用していますが、ビルドとパッケージ化のみを確認し、実機ではテストしていません。1.26.1228 build 0930 の経路切り替えの修正は、実際に問題が起きたネットワークや、実際の Wi-Fi の切り替え、ケーブルの抜き差しではまだ検証していません。詳細（繁体字中国語）は[スリープ復帰後のウインドウ停止](https://github.com/VaderChen/YourDesk/blob/1.26.1228-build-1215/docs/VIEWER-REDRAW-2026-12-25.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- macOS 연결 창이 완전히 멈추던 문제를 수정했습니다. 창을 Dock으로 최소화했거나 창이 완전히 가려졌거나 화면이 잠긴 동안 해당 Mac이 잠자기와 깨어나기를 두 번 반복하면, 창이 응답하지 않아 강제 종료해야 했습니다. 1.26.1225 build 0710부터 1.26.1228 build 0930까지의 버전이 해당합니다.
- 그래픽 엔진을 Ebitengine 2.9.11로 업데이트했습니다. macOS 화면 동기화에 관한 엔진의 다른 수정 사항도 포함됩니다.
- [1.26.1228 build 0930](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1228-build-0930)의 모든 수정 사항을 포함합니다. 패킷이 많이 손실되면 사용할 수 있는 다른 경로로 자동 전환하며, 멈춘 뒤 재연결도 빠릅니다. 1.26.1227 이전 버전에서 업데이트하는 경우 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 릴리스 노트의 두 가지 동작 변경도 확인하세요.

첫 번째 수정은 조작하는 쪽 Mac, 즉 원격 화면을 보는 데 사용하는 Mac만 업데이트하면 적용됩니다. 업데이트한 다음 연결 창을 다시 여세요. 호스트가 이전 버전이어도 연결할 수 있습니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

위 결과는 macOS에서 깨어남 알림을 모의로 보내 테스트한 것이며, 컴퓨터를 실제로 잠자기 상태로 전환하지는 않았습니다. 이전에는 매번 두 번째로 깨어난 뒤 멈췄지만, 업데이트 후에는 26회 모두 화면 표시가 재개되었고 화면이 갱신되는 동안의 CPU 사용량도 늘지 않았습니다. 창이 멈추는 원인은 하나가 아닐 수 있습니다. 업데이트 후에도 발생하면 당시 상황을 알려 주세요. Windows 버전은 같은 버전의 엔진을 사용하며, 빌드와 패키징만 확인했고 실기기에서 테스트하지 않았습니다. 1.26.1228 build 0930의 네트워크 경로 수정은 실제로 문제가 발생한 네트워크나 실제 Wi-Fi 전환, 네트워크 케이블 분리 상황에서 아직 검증하지 않았습니다. 자세한 내용(번체 중국어)은 [잠자기 후 창 멈춤](https://github.com/VaderChen/YourDesk/blob/1.26.1228-build-1215/docs/VIEWER-REDRAW-2026-12-25.md)을 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
