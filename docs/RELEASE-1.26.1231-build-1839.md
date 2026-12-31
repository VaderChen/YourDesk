## 繁體中文

- 持續掉包時畫面與聲音不再反覆停住：模擬掉包 1～3%，每 10 分鐘的停頓由 13～225 次降為 0 次，同時貼上檔案時也一樣。
- 線路突然變慢時延遲更短：由 100 降為 6 Mbps 時，畫面延遲由約 290 降為 115 毫秒；線路恢復後，畫面也立即回到原本的速度。
- 中斷與睡眠後更快恢復：網路中斷超過 1 秒時，恢復後到畫面更新的等待由平均約 0.4～2.9 秒降為 0.1～0.5 秒。模擬電腦睡眠時，待機中的遠端由約 43 秒縮短為約 1 秒就能再次連線。
- macOS 觀看遠端畫面更省資源：播放 1080p 時記憶體由約 267 降為 172 MB，4K 由約 530 降為 227 MB；處理器的工作量（週期數）減少約 40～76%。使用 Apple 晶片時，顯示卡直接讀取解碼後的畫面。畫面靜止時也更省電，新畫面顯示得更快。
- 傳送畫面與檔案時的 CPU 用量降低：兩端都更新時，傳輸部分的處理器週期在被控端少約 43%，檢視端少約 25%。在同一台電腦測試，傳檔速度快約四成，每 MB 的 CPU 少約 25～39%。
- 修正 macOS 被控端沒有螢幕錄製權限、改用備用截圖時，記憶體不斷增加的問題。
- 修正對方在剪貼簿內容送完前中斷剪貼簿連線後，畫面與聲音一直受到限制的問題。
- 包含 [1.26.1230 build 1446](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1230-build-1446) 的所有修正。從 1.26.1227 之前的版本更新時，請一併參考 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 說明中的兩項行為改變。

建議兩端都更新並重新連線，新舊版本之間仍可互相連線。掉包、線路變慢時的畫面改善在被控端，操作與上傳的改善以及觀看時的省電在檢視端。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以上數字來自 macOS 實測、本機播放與模擬的網路環境，尚未在實際的慢速網路、無線網路漫遊、真正的睡眠喚醒與長時間的跨網路連線驗證。本版改用修改過的繪圖引擎與網路函式庫，加密方式不變，原始碼與授權隨專案提供。Windows 與 Linux 只確認可以建置與封裝，沒有在實機測試；macOS 13、全螢幕與 120 Hz 螢幕也尚未驗證。詳見[網路不穩時的行為](https://github.com/VaderChen/YourDesk/blob/1.26.1231-build-1839/docs/PACKET-LOSS-2026-12-25.md)與 [macOS 檢視端的繪製](https://github.com/VaderChen/YourDesk/blob/1.26.1231-build-1839/docs/VIEWER-REDRAW-2026-12-25.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Picture and sound no longer freeze repeatedly on lossy networks: with 1–3% simulated packet loss, freezes per 10 minutes dropped from 13–225 to 0, including while pasting files.
- Less delay when the connection suddenly slows down: when it dropped from 100 to 6 Mbps, picture delay went from about 290 to 115 ms. The picture also returns to full speed as soon as the connection recovers.
- Faster recovery after interruptions and sleep: for network interruptions longer than 1 second, the average wait for a new picture dropped from about 0.4–2.9 to 0.1–0.5 seconds. In simulated sleep, an idle host became reachable again in about 1 second instead of about 43.
- Viewing a remote screen on macOS uses fewer resources: memory dropped from about 267 to 172 MB for 1080p and from about 530 to 227 MB for 4K, with about 40–76% fewer processor cycles. On Apple silicon the GPU now reads decoded frames directly. A still picture also uses less power, and new frames appear sooner.
- Sending the picture and files takes less CPU: with both sides updated, the transport part uses about 43% fewer processor cycles on the host and about 25% fewer on the viewer. When tested on one computer, file transfer was about 40% faster with about 25–39% less CPU time per MB.
- Fixed memory growing without limit on a macOS host that lacks Screen Recording permission and falls back to screenshots.
- Fixed picture and sound staying restricted after the other side closed the clipboard connection before all clipboard data had been sent.
- Includes every fix in [1.26.1230 build 1446](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1230-build-1446). When updating from a version before 1.26.1227, also see the two behavior changes in the [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) notes.

We recommend updating both computers and reconnecting; old and new versions can still connect to each other. The picture improvements on lossy or slowing connections come from the host. The improvements to input and uploads, and the savings while viewing, come from the viewer.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

These figures come from measurements on macOS, local playback and simulated networks. They have not been verified on real slow networks, during Wi-Fi roaming, after real sleep and wake, or in long sessions across networks. This version uses modified graphics and network libraries; encryption is unchanged, and their source code and licenses are included in the project. The Windows and Linux versions were only confirmed to build and package, not tested on real hardware. macOS 13, full screen and 120 Hz displays have not been verified either. Details (Traditional Chinese): [behavior on unstable networks](https://github.com/VaderChen/YourDesk/blob/1.26.1231-build-1839/docs/PACKET-LOSS-2026-12-25.md) and [drawing in the macOS viewer](https://github.com/VaderChen/YourDesk/blob/1.26.1231-build-1839/docs/VIEWER-REDRAW-2026-12-25.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- パケット損失が続いても、画面と音声が何度も止まらなくなりました。1～3% の損失を模擬したテストでは、10 分あたりの停止が 13～225 回から 0 回になり、ファイルを貼り付けている間も同様です。
- 回線が急に遅くなったときの遅延が短くなりました。100 Mbps から 6 Mbps に下がった場合、画面の遅延は約 290 ミリ秒から 115 ミリ秒になりました。回線が回復すると、画面もすぐに元の速度に戻ります。
- 中断やスリープの後の復帰が速くなりました。1 秒を超えるネットワークの中断では、復帰後に画面が更新されるまでの待ち時間が平均約 0.4～2.9 秒から 0.1～0.5 秒になりました。スリープを模擬したテストでは、待機中の接続先に再び接続できるまでの時間が約 43 秒から約 1 秒になりました。
- macOS でリモート画面を表示するときの負荷を減らしました。メモリは 1080p で約 267 MB から 172 MB、4K で約 530 MB から 227 MB になり、プロセッサーのサイクル数は約 40～76% 減りました。Apple シリコンでは、GPU がデコード後の画面を直接読み取ります。画面が静止しているときの消費電力も減り、新しい画面がより早く表示されます。
- 画面とファイルの送信に使う CPU を減らしました。両側を更新した場合、転送部分のプロセッサーのサイクル数は接続先で約 43%、操作側で約 25% 減ります。1 台のコンピューターでのテストでは、ファイル転送は約 4 割速くなり、1 MB あたりの CPU 使用量は約 25～39% 減りました。
- 画面収録の許可がない macOS の接続先が代替のスクリーンショットを使うときに、メモリ使用量が増え続ける問題を修正しました。
- クリップボードの内容を送り終える前に相手側がクリップボードの接続を閉じると、画面と音声が制限されたままになる問題を修正しました。
- [1.26.1230 build 1446](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1230-build-1446) のすべての修正を含みます。1.26.1227 より前のバージョンから更新する場合は、[1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) のリリースノートにある 2 つの動作変更もご確認ください。

両側を更新してから再接続することをおすすめします。新旧のバージョン間でも引き続き接続できます。パケット損失や回線の速度低下に対する画面の改善は接続先側、操作とアップロードの改善および表示中の省電力化は操作側の更新で有効になります。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以上の数値は、macOS での実測、ローカル再生、模擬ネットワークでの結果です。実際の低速なネットワーク、Wi-Fi のローミング、実際のスリープと復帰、ネットワークをまたぐ長時間の接続ではまだ検証していません。このバージョンでは変更を加えた描画エンジンとネットワークライブラリを使用しています。暗号化の方式は変わらず、ソースコードとライセンスはプロジェクトに含まれています。Windows 版と Linux 版はビルドとパッケージ化のみを確認し、実機ではテストしていません。macOS 13、フルスクリーン、120 Hz ディスプレイも未検証です。詳細（繁体字中国語）は[不安定なネットワークでの動作](https://github.com/VaderChen/YourDesk/blob/1.26.1231-build-1839/docs/PACKET-LOSS-2026-12-25.md)と [macOS ビューアーの描画](https://github.com/VaderChen/YourDesk/blob/1.26.1231-build-1839/docs/VIEWER-REDRAW-2026-12-25.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 패킷 손실이 계속되어도 화면과 소리가 반복해서 멈추지 않습니다. 1~3%의 손실을 모의한 테스트에서 10분당 멈춤이 13~225회에서 0회로 줄었으며, 파일을 붙여넣는 동안에도 마찬가지입니다.
- 회선이 갑자기 느려질 때의 지연이 줄었습니다. 100Mbps에서 6Mbps로 떨어졌을 때 화면 지연이 약 290밀리초에서 115밀리초로 줄었습니다. 회선이 회복되면 화면도 바로 원래 속도로 돌아옵니다.
- 중단이나 잠자기 후 더 빨리 복구됩니다. 네트워크가 1초 넘게 끊긴 경우, 복구된 뒤 화면이 갱신될 때까지의 대기 시간이 평균 약 0.4~2.9초에서 0.1~0.5초로 줄었습니다. 잠자기를 모의한 테스트에서 대기 중인 호스트에 다시 연결할 수 있을 때까지의 시간이 약 43초에서 약 1초로 줄었습니다.
- macOS에서 원격 화면을 볼 때 자원을 덜 사용합니다. 메모리는 1080p에서 약 267MB에서 172MB로, 4K에서 약 530MB에서 227MB로 줄었고, 프로세서 사이클은 약 40~76% 줄었습니다. Apple Silicon에서는 GPU가 디코딩된 화면을 직접 읽습니다. 화면이 정지해 있을 때의 전력 사용도 줄고 새 화면이 더 빨리 표시됩니다.
- 화면과 파일을 보낼 때 CPU를 덜 사용합니다. 양쪽을 모두 업데이트하면 전송 부분의 프로세서 사이클이 호스트에서 약 43%, 조작하는 쪽에서 약 25% 줄어듭니다. 컴퓨터 한 대에서 테스트한 결과 파일 전송은 약 40% 빨라졌고 1MB당 CPU 사용량은 약 25~39% 줄었습니다.
- 화면 기록 권한이 없는 macOS 호스트가 대체 스크린샷을 사용할 때 메모리 사용량이 계속 늘어나던 문제를 수정했습니다.
- 클립보드 내용을 다 보내기 전에 상대가 클립보드 연결을 닫으면 화면과 소리가 계속 제한되던 문제를 수정했습니다.
- [1.26.1230 build 1446](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1230-build-1446)의 모든 수정 사항을 포함합니다. 1.26.1227 이전 버전에서 업데이트하는 경우 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 릴리스 노트의 두 가지 동작 변경도 확인하세요.

양쪽을 모두 업데이트한 뒤 다시 연결하는 것을 권장합니다. 새 버전과 이전 버전은 계속 서로 연결할 수 있습니다. 패킷 손실이나 회선 속도 저하 시의 화면 개선은 호스트를, 조작과 업로드의 개선 및 화면을 볼 때의 절전은 조작하는 쪽을 업데이트하면 적용됩니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

위 수치는 macOS에서의 측정, 로컬 재생, 모의 네트워크의 결과입니다. 실제 느린 네트워크, Wi-Fi 로밍, 실제 잠자기와 깨어나기, 네트워크를 넘는 장시간 연결에서는 아직 검증하지 않았습니다. 이 버전은 수정한 그래픽 엔진과 네트워크 라이브러리를 사용합니다. 암호화 방식은 바뀌지 않았으며 소스 코드와 라이선스는 프로젝트에 포함되어 있습니다. Windows와 Linux 버전은 빌드와 패키징만 확인했고 실기기에서 테스트하지 않았습니다. macOS 13, 전체 화면, 120Hz 디스플레이도 아직 검증하지 않았습니다. 자세한 내용(번체 중국어)은 [불안정한 네트워크에서의 동작](https://github.com/VaderChen/YourDesk/blob/1.26.1231-build-1839/docs/PACKET-LOSS-2026-12-25.md)과 [macOS 뷰어의 화면 그리기](https://github.com/VaderChen/YourDesk/blob/1.26.1231-build-1839/docs/VIEWER-REDRAW-2026-12-25.md)를 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
