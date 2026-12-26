## 繁體中文

- 網路不穩時更順暢：封包遺失造成的長時間畫面停頓大幅減少，點擊、按鍵與小範圍的畫面更新也恢復得更快。
- 網路中斷約 30 秒以內時，檔案傳輸與命令列視窗會自動繼續。同時接著有線網路與 Wi-Fi 時，其中一個中斷會自動改走另一個，連線保留。
- 貼上或傳送許多小檔案，以及複製圖片或大段文字到另一端，明顯加快。
- 修正在 Mac 貼上遠端檔案時，檔案尾端可能多出一串零，複製仍顯示成功。
- 修正以 Mac 觸控板操作 macOS 被控端時，慢速捲動沒有反應、快速捲動又移動過多；並支援水平捲動。
- 遠端聲音在延遲較高或遺失封包的網路上不再頻繁中斷。
- 連線更可靠：開始連線時網路短暫停頓不再直接失敗；無法完成的連線會在 30 秒後結束並說明原因，不再一直停在「連線中」。
- 修正遠端程式忙碌時，在命令列視窗貼上較多文字就要求重新連線。
- 設定檔損壞時程式仍可啟動，並保留原檔；硬體編碼或解碼短暫中斷後會自動恢復使用。

請更新兩端並重新連線。任一端是前一版時仍可互相連線：畫面停頓、聲音中斷與連線失敗的改善主要在被控端，貼上檔案、檔案視窗與命令列視窗的改善主要在連線端；自動改走另一個網路、觸控板捲動的完整效果與聲音補償需要兩端都更新。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以下均為 macOS 上的模擬結果，數字會因硬體、網路與畫面內容而異。往返延遲 40 ms、遺失 2% 的網路，約 17 分鐘的串流中，超過 0.8 秒的畫面停頓由 41 次降為 0 次。往返延遲 100 ms、傳送 64 個 3 KB 檔案，上傳由 21.5 秒降為 6.0 秒，下載由 20.7 秒降為 7.2 秒。100 Mbps、往返延遲 30 ms 時，複製 10 MiB 圖片由 17～21 秒降為約 1 秒。往返延遲超過約 30 ms 又正在播放遠端聲音時，畫面停頓的改善不會啟用。沒有遺失封包時，聲音比以前晚約 40 ms 播放。尚未在 Windows 與 Android 實機、實際拔除網路線或切換 Wi-Fi、休眠喚醒及跨網路環境驗證。Windows 被控端的觸控板捲動換算尚未調整。詳見[封包遺失](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/PACKET-LOSS-2026-12-25.md)、[網路中斷與切換](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/NETWORK-SWITCH-2026-12-25.md)、[檔案傳輸速度](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md)、[遠端聲音](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/REMOTE-AUDIO.md)與[建立與結束連線的時間](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/CONNECT-TIME-2026-12-25.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Smoother on unreliable networks: long screen freezes caused by packet loss are far less frequent, and clicks, key presses and small screen updates recover faster.
- After a network interruption of up to about 30 seconds, file transfers and command-line windows continue on their own. With both wired and Wi-Fi networks connected, losing one now moves the session to the other instead of ending it.
- Pasting or transferring many small files, and copying images or large text to the other side, are much faster.
- Fixed files pasted from a remote computer on a Mac sometimes gaining a run of zero bytes at the end while still being reported as copied.
- Fixed trackpad scrolling from a Mac to a macOS host: slow scrolling did nothing and fast scrolling moved too far. Horizontal scrolling now works too.
- Remote audio no longer cuts out frequently on networks with high latency or packet loss.
- More reliable connections: a brief network pause while connecting no longer causes a failure, and a connection that cannot be completed now ends after 30 seconds with a reason instead of staying on “Connecting”.
- Fixed the command-line window asking to reconnect after pasting longer text while the remote program is busy.
- The app still starts when a settings file is damaged and keeps the original file. Hardware encoding and decoding resume automatically after a brief interruption.

Update both sides, then reconnect. Either side still works with the previous version. The fixes for screen freezes, audio dropouts and failed connections are mainly in the host; those for pasting files, the file window and the command-line window are mainly in the viewer. Moving to another network, full trackpad scrolling and audio loss concealment need both sides updated.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

All figures below come from simulations on macOS and vary with hardware, network and content. On a network with a 40 ms round trip and 2% loss, screen freezes longer than 0.8 seconds fell from 41 to 0 over about 17 minutes of streaming. With a 100 ms round trip, uploading 64 files of 3 KB fell from 21.5 to 6.0 seconds, and downloading them from 20.7 to 7.2 seconds. At 100 Mbps with a 30 ms round trip, copying a 10 MiB image fell from 17–21 seconds to about 1 second. The freeze improvement is not active while remote audio is playing on connections with a round trip above about 30 ms. Without packet loss, audio plays about 40 ms later than before. Windows and Android hardware, unplugging a real network cable or switching Wi-Fi, sleep/wake and connections across networks remain unverified. Trackpad scrolling on Windows hosts has not been adjusted yet. Details (Traditional Chinese): [packet loss](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/PACKET-LOSS-2026-12-25.md), [network interruptions and switching](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/NETWORK-SWITCH-2026-12-25.md), [file transfer speed](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md), [remote audio](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/REMOTE-AUDIO.md) and [connection times](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/CONNECT-TIME-2026-12-25.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- 不安定なネットワークでより滑らかになりました。パケット損失による長い画面の停止が大幅に減り、クリック、キー入力、小さな画面更新も早く回復します。
- 約 30 秒以内のネットワーク切断であれば、ファイル転送とコマンドラインウィンドウは自動的に再開します。有線と Wi-Fi の両方につながっている場合は、一方が切れてももう一方へ自動的に切り替わり、接続を維持します。
- 多数の小さなファイルの貼り付けや転送と、画像や長いテキストの相手側へのコピーが大幅に速くなりました。
- Mac でリモートファイルを貼り付けると、コピー成功と表示されてもファイルの末尾に余分なゼロが付くことがある問題を修正しました。
- Mac のトラックパッドで macOS の接続先を操作するとき、ゆっくりスクロールすると反応せず、速くスクロールすると動きすぎる問題を修正しました。横スクロールにも対応しました。
- 遅延やパケット損失の大きいネットワークで、リモート音声が頻繁に途切れなくなりました。
- 接続の信頼性を高めました。接続開始時にネットワークが一時的に止まっても失敗しなくなり、完了できない接続は「接続中」のままにならず、30 秒後に理由を表示して終了します。
- リモートのプログラムが処理中のとき、コマンドラインウィンドウに長めのテキストを貼り付けると再接続を求められる問題を修正しました。
- 設定ファイルが壊れていてもアプリを起動でき、元のファイルも残します。ハードウェアのエンコードやデコードは、一時的に中断しても自動的に再開します。

両側を更新してから再接続してください。どちらか一方が前のバージョンでも接続できます。画面の停止、音声の途切れ、接続失敗の改善は主に接続先側、ファイルの貼り付け、ファイルウィンドウ、コマンドラインウィンドウの改善は主に表示側に含まれます。別のネットワークへの自動切り替え、トラックパッドスクロールの完全な動作、音声の損失補完には両側の更新が必要です。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以下はすべて macOS でのシミュレーション結果で、ハードウェア、ネットワーク、画面の内容によって変わります。往復 40 ms、損失 2% のネットワークで約 17 分間ストリーミングした場合、0.8 秒を超える画面の停止は 41 回から 0 回に減りました。往復 100 ms で 3 KB のファイル 64 個を転送した場合、アップロードは 21.5 秒から 6.0 秒、ダウンロードは 20.7 秒から 7.2 秒に短縮しました。100 Mbps、往復 30 ms で 10 MiB の画像をコピーした場合、17～21 秒から約 1 秒に短縮しました。往復が約 30 ms を超える接続でリモート音声を再生している間は、画面の停止を減らす改善は働きません。パケット損失がない場合、音声は以前より約 40 ms 遅れて再生されます。Windows と Android の実機、実際のケーブルの抜き差しや Wi-Fi の切り替え、スリープ復帰、異なるネットワーク間での検証は未実施です。Windows の接続先でのトラックパッドスクロールの換算は未調整です。詳細（繁体字中国語）は[パケット損失](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/PACKET-LOSS-2026-12-25.md)、[ネットワークの切断と切り替え](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/NETWORK-SWITCH-2026-12-25.md)、[ファイル転送速度](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md)、[リモート音声](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/REMOTE-AUDIO.md)、[接続の確立と終了にかかる時間](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/CONNECT-TIME-2026-12-25.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 불안정한 네트워크에서 더 부드러워졌습니다. 패킷 손실로 화면이 오래 멈추는 일이 크게 줄고, 클릭, 키 입력, 작은 화면 업데이트도 더 빨리 회복됩니다.
- 네트워크가 약 30초 이내로 끊긴 경우 파일 전송과 명령줄 창이 자동으로 이어집니다. 유선과 Wi-Fi에 모두 연결되어 있으면 한쪽이 끊겨도 다른 쪽으로 자동 전환하여 연결을 유지합니다.
- 작은 파일 여러 개를 붙여 넣거나 전송할 때, 그리고 이미지나 긴 텍스트를 상대 쪽으로 복사할 때 훨씬 빨라졌습니다.
- Mac에서 원격 파일을 붙여 넣으면 복사에 성공한 것으로 표시되어도 파일 끝에 0이 추가될 수 있던 문제를 수정했습니다.
- Mac 트랙패드로 macOS 호스트를 조작할 때 느린 스크롤은 반응하지 않고 빠른 스크롤은 너무 많이 움직이던 문제를 수정했습니다. 가로 스크롤도 지원합니다.
- 지연이 크거나 패킷이 손실되는 네트워크에서 원격 오디오가 더 이상 자주 끊기지 않습니다.
- 연결이 더 안정적입니다. 연결을 시작할 때 네트워크가 잠시 멈춰도 바로 실패하지 않으며, 완료할 수 없는 연결은 “연결 중”에 머물지 않고 30초 뒤 이유를 표시하고 종료합니다.
- 원격 프로그램이 작업 중일 때 명령줄 창에 긴 텍스트를 붙여 넣으면 다시 연결하라고 하던 문제를 수정했습니다.
- 설정 파일이 손상되어도 앱을 시작할 수 있으며 원본 파일을 보존합니다. 하드웨어 인코딩과 디코딩은 잠시 중단되어도 자동으로 다시 사용합니다.

양쪽을 모두 업데이트한 다음 다시 연결하세요. 한쪽이 이전 버전이어도 연결할 수 있습니다. 화면 멈춤, 오디오 끊김, 연결 실패의 개선은 주로 호스트에, 파일 붙여넣기, 파일 창, 명령줄 창의 개선은 주로 뷰어에 포함됩니다. 다른 네트워크로 자동 전환, 트랙패드 스크롤의 완전한 동작, 오디오 손실 보상은 양쪽 모두 업데이트해야 합니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

아래 수치는 모두 macOS에서 시뮬레이션한 결과이며 하드웨어, 네트워크, 화면 내용에 따라 달라집니다. 왕복 40 ms, 손실 2%인 네트워크에서 약 17분간 스트리밍할 때 0.8초를 넘는 화면 멈춤은 41회에서 0회로 줄었습니다. 왕복 100 ms에서 3 KB 파일 64개를 전송할 때 업로드는 21.5초에서 6.0초로, 다운로드는 20.7초에서 7.2초로 줄었습니다. 100 Mbps, 왕복 30 ms에서 10 MiB 이미지를 복사할 때는 17~21초에서 약 1초로 줄었습니다. 왕복 시간이 약 30 ms를 넘는 연결에서 원격 오디오를 재생하는 동안에는 화면 멈춤 개선이 작동하지 않습니다. 패킷 손실이 없을 때 오디오는 이전보다 약 40 ms 늦게 재생됩니다. Windows와 Android 실기기, 실제 네트워크 케이블 분리나 Wi-Fi 전환, 절전 복귀, 서로 다른 네트워크 간 연결은 아직 검증하지 않았습니다. Windows 호스트의 트랙패드 스크롤 환산은 아직 조정하지 않았습니다. 자세한 내용(번체 중국어)은 [패킷 손실](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/PACKET-LOSS-2026-12-25.md), [네트워크 중단과 전환](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/NETWORK-SWITCH-2026-12-25.md), [파일 전송 속도](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md), [원격 오디오](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/REMOTE-AUDIO.md), [연결 및 종료 시간](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0900/docs/CONNECT-TIME-2026-12-25.md)을 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
