## 繁體中文

- 檔案傳輸視窗的上傳與下載明顯加快，延遲較高的網路差異最大；兩端都更新時效果最好。
- 關閉連線、檔案傳輸或命令列視窗時會立即通知對方，可以馬上重新連線。IP 直連在檢視端當掉或斷網後，也能更快接回。
- macOS 被控端串流時使用更少 CPU 與記憶體，並修正靜止畫面與小尺寸畫面的色偏。
- macOS 遠端視窗從 Dock 還原不再等待數秒，開啟連線時也不再偶爾晚 10 秒以上才出現。
- 修正長時間執行會逐漸占用網路資源、中斷的上傳會讓被控端拒絕新的上傳，以及主視窗選取的文字會自動取消的問題。

請更新被控端並重新連線，檢視端建議一併更新。任一端是前一版時仍可互相連線；只更新檢視端時，下載會部分加速，其餘情況的傳檔速度與前一版相同。網路頻寬幾乎用滿時，同時傳檔會降低遠端畫面的更新率。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以下均在 macOS 測得，數字會因硬體、網路與畫面內容而異。模擬 100 Mbps、往返 30 ms 的網路，下載由每秒 120 KB 提升至 1,862 KB，上傳由 120 KB 提升至 595 KB。1080p HEVC 串流時，被控端 CPU 由約 11% 降至 4%，記憶體尖峰由 76～83 MB 降至 42～48 MB。在同一台 Mac 連續串流兩小時，沒有停頓或斷線。Linux Host 在 Ubuntu 24.04 容器內測試。尚未在 Windows 實機、正式中央伺服器、實際 Wi-Fi 切換、休眠喚醒及跨網路環境驗證。詳見[檔案傳輸速度](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md)、[macOS 擷取與編碼](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/ZERO-COPY-CAPTURE-2026-12-25.md)、[主動結束連線](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/SESSION-SHUTDOWN-2026-12-25.md)與[長時間執行](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/LONG-RUN-RESOURCES-2026-12-25.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Uploads and downloads in the file transfer window are much faster, most noticeably on high-latency networks. Update both sides for the full benefit.
- Closing a session, file transfer window or command-line window now notifies the other side at once, so you can reconnect immediately. Direct IP connections also recover sooner after the viewer crashes or loses its network.
- macOS hosts use less CPU and memory while streaming, and color shifts on still screens and small streams are fixed.
- On macOS, restoring a remote window from the Dock no longer takes several seconds, and a new remote window no longer occasionally appears more than 10 seconds late.
- Fixed network resources slowly accumulating over long runs, interrupted uploads causing the host to refuse new ones, and selected text in the main window being deselected by itself.

Update the host, then reconnect. We recommend updating the viewer too. Either side still works with the previous version. If only the viewer is updated, downloads gain part of the improvement; otherwise transfers run at the previous speed. When the connection is almost fully used, transferring files at the same time lowers the remote screen's frame rate.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

All figures below were measured on macOS and vary with hardware, network and content. On a simulated 100 Mbps link with a 30 ms round trip, downloads rose from 120 to 1,862 KB/s and uploads from 120 to 595 KB/s. For 1080p HEVC streaming, host CPU fell from about 11% to 4%, and peak host memory from 76–83 MB to 42–48 MB. A two-hour continuous stream on one Mac had no stalls or disconnections. The Linux Host was tested in an Ubuntu 24.04 container. Windows hardware, the production central server, real Wi-Fi switching, sleep/wake and connections across networks remain unverified. Details (Traditional Chinese): [file transfer speed](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md), [macOS capture and encoding](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/ZERO-COPY-CAPTURE-2026-12-25.md), [ending sessions](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/SESSION-SHUTDOWN-2026-12-25.md) and [long runs](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/LONG-RUN-RESOURCES-2026-12-25.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- ファイル転送ウィンドウのアップロードとダウンロードが大幅に速くなりました。遅延の大きいネットワークほど効果があり、両側を更新すると最も速くなります。
- 接続、ファイル転送、コマンドラインのウィンドウを閉じると相手側へすぐに通知し、直後に再接続できます。IP 直接接続では、表示側の異常終了や回線切断の後も以前より早く復帰します。
- macOS の接続先は、ストリーミング中の CPU とメモリの使用量が減りました。静止画面と小さいサイズの画面で色がずれる問題も修正しました。
- macOS で、リモートウィンドウを Dock から戻す際に数秒待つ問題と、接続時のウィンドウ表示がまれに 10 秒以上遅れる問題を修正しました。
- 長時間の実行でネットワーク資源を少しずつ占有する問題、中断したアップロードが原因で接続先が新しいアップロードを拒否する問題、メインウィンドウで選択した文字の選択が自動的に解除される問題を修正しました。

接続先を更新してから再接続してください。表示側の更新も推奨します。どちらか一方が前のバージョンでも接続できます。表示側だけを更新した場合はダウンロードが部分的に速くなり、それ以外の転送速度は前のバージョンと同じです。回線の帯域をほぼ使い切っている場合、同時にファイルを転送するとリモート画面の更新頻度が下がります。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以下はすべて macOS での測定値で、ハードウェア、ネットワーク、画面の内容によって変わります。100 Mbps・往復 30 ms の模擬ネットワークでは、ダウンロードが 120 KB/s から 1,862 KB/s に、アップロードが 120 KB/s から 595 KB/s に向上しました。1080p HEVC のストリーミングでは、接続先の CPU 使用率が約 11% から 4% に、メモリ使用量のピークが 76～83 MB から 42～48 MB に下がりました。同じ Mac 上で 2 時間連続してストリーミングし、停止や切断はありませんでした。Linux Host は Ubuntu 24.04 コンテナーで試験しました。Windows 実機、本番の中央サーバー、実際の Wi-Fi 切り替え、スリープ復帰、異なるネットワーク間での検証は未実施です。詳細（繁体字中国語）は[ファイル転送速度](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md)、[macOS のキャプチャーとエンコード](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/ZERO-COPY-CAPTURE-2026-12-25.md)、[接続の終了](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/SESSION-SHUTDOWN-2026-12-25.md)、[長時間実行](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/LONG-RUN-RESOURCES-2026-12-25.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 파일 전송 창의 업로드와 다운로드가 훨씬 빨라졌습니다. 지연이 큰 네트워크일수록 차이가 크며, 양쪽을 모두 업데이트하면 가장 빠릅니다.
- 연결, 파일 전송, 명령줄 창을 닫으면 상대방에게 즉시 알리므로 바로 다시 연결할 수 있습니다. IP 직접 연결은 뷰어가 비정상 종료되거나 네트워크가 끊긴 뒤에도 더 빨리 복구됩니다.
- macOS 호스트가 스트리밍 중에 사용하는 CPU와 메모리가 줄었고, 정지 화면과 작은 크기의 화면에서 색이 달라지는 문제를 수정했습니다.
- macOS에서 원격 창을 Dock에서 복원할 때 몇 초씩 기다리던 문제와, 연결 시 창이 가끔 10초 이상 늦게 나타나던 문제를 수정했습니다.
- 장시간 실행하면 네트워크 자원을 조금씩 차지하던 문제, 중단된 업로드 때문에 호스트가 새 업로드를 거부하던 문제, 기본 창에서 선택한 텍스트가 저절로 해제되던 문제를 수정했습니다.

호스트를 업데이트한 다음 다시 연결하세요. 뷰어도 함께 업데이트하는 것이 좋습니다. 한쪽이 이전 버전이어도 연결할 수 있습니다. 뷰어만 업데이트하면 다운로드가 일부 빨라지고, 그 밖의 전송 속도는 이전 버전과 같습니다. 네트워크 대역폭을 거의 다 쓰는 상태에서 파일을 함께 전송하면 원격 화면의 갱신 빈도가 낮아집니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

아래 수치는 모두 macOS에서 측정했으며 하드웨어, 네트워크, 화면 내용에 따라 달라집니다. 100 Mbps, 왕복 30 ms의 모의 네트워크에서 다운로드는 120 KB/s에서 1,862 KB/s로, 업로드는 120 KB/s에서 595 KB/s로 빨라졌습니다. 1080p HEVC 스트리밍에서 호스트 CPU 사용률은 약 11%에서 4%로, 최대 메모리 사용량은 76~83 MB에서 42~48 MB로 줄었습니다. 같은 Mac에서 2시간 연속 스트리밍하는 동안 멈춤이나 연결 끊김이 없었습니다. Linux Host는 Ubuntu 24.04 컨테이너에서 테스트했습니다. Windows 실기기, 정식 중앙 서버, 실제 Wi-Fi 전환, 절전 복귀, 서로 다른 네트워크 간 연결은 아직 검증하지 않았습니다. 자세한 내용(번체 중국어)은 [파일 전송 속도](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md), [macOS 캡처와 인코딩](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/ZERO-COPY-CAPTURE-2026-12-25.md), [연결 종료](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/SESSION-SHUTDOWN-2026-12-25.md), [장시간 실행](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-0710/docs/LONG-RUN-RESOURCES-2026-12-25.md)을 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
