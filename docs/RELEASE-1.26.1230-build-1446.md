## 繁體中文

- 網路較慢時畫面更順：線路頻寬不足時，畫面不再反覆停頓，操作延遲也明顯縮短。模擬 3～10 Mbps、畫面持續大幅變動時，一分鐘內的停頓由約 25～50 次降為 0 次，延遲由約 0.6～1.3 秒降為約 0.1 秒。
- 網路短暫中斷後更快恢復：模擬往返 40 毫秒、中斷不到 1 秒時，網路恢復後到畫面更新的等待，由平均約 0.5～1.3 秒降為約 0.1～0.6 秒，中斷期間的點擊與按鍵也更快送達。掉包較多時，遠端聲音不再停住數秒。
- 貼上遠端檔案：區域網路上更快，模擬 1 Gbps 時約為 2.6 倍；在慢速網路貼上時畫面不再反覆停住，貼上之後畫面也不再變慢一段時間。
- 檔案傳輸更快、更省電：在同一台電腦測試約為兩倍，兩端每 MB 的 CPU 用量減少約六到七成。模擬 5～100 Mbps 的線路時快 1.1～2.4 倍。
- macOS 更省電、更省記憶體：觀看遠端畫面時 CPU 減少約 37～48%，被控端捲動畫面時減少約 28%。縮小視窗、切換螢幕或改變解析度後，不再保留舊尺寸佔用的記憶體。
- 修正在 Mac 複製圖片後，另一端有時沒有收到的問題；連續複製或收到大圖後，記憶體也不再持續增加。
- 包含 [1.26.1228 build 1215](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1228-build-1215) 的所有修正。從 1.26.1227 之前的版本更新時，請一併參考 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 說明中的兩項行為改變。

建議兩端都更新並重新連線。只更新一端時仍可互相連線、貼上與傳檔，但檔案傳輸與貼上的加速需要兩端都更新才完整；慢速網路的畫面改善在被控端，觀看時的省電在連線端。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以上數字來自 macOS 實測與模擬的網路環境，並以真實的 WebRTC 連線傳送，尚未在實際的慢速網路、無線網路漫遊與區域網路驗證。已知的取捨：頻寬不足時會優先維持畫面，在 6～20 Mbps 且緩衝較小的線路上，同時貼上檔案的速度約只剩一半；另一個程式同時大量上傳時，畫面會讓出一部分頻寬。Windows 與 Linux 只確認可以建置與封裝，沒有在實機測試；macOS 的全螢幕與 120 Hz 螢幕也尚未驗證。詳見[網路不穩與頻寬不足時的行為](https://github.com/VaderChen/YourDesk/blob/1.26.1230-build-1446/docs/PACKET-LOSS-2026-12-25.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Smoother picture on slow networks: when the connection cannot keep up, the picture no longer freezes again and again, and input lag is much shorter. In simulations at 3–10 Mbps with constant large screen changes, freezes per minute dropped from about 25–50 to 0, and delay from about 0.6–1.3 seconds to about 0.1 seconds.
- Faster recovery from brief network interruptions: in simulations with a 40 ms round trip and interruptions shorter than 1 second, the average wait for a new picture once the network returned dropped from about 0.5–1.3 to 0.1–0.6 seconds. Clicks and keystrokes made during the interruption also arrive sooner. Remote audio no longer goes silent for several seconds when many packets are lost.
- Pasting remote files: faster on local networks, about 2.6 times in a simulated 1 Gbps network. On slow networks the picture no longer freezes repeatedly while pasting, and it no longer stays slow for a while afterwards.
- File transfer is faster and uses less power: about twice as fast when tested on one computer, with about 60–70% less CPU time per MB on both sides. On simulated 5–100 Mbps connections it was 1.1–2.4 times faster.
- Lower CPU and memory use on macOS: about 37–48% less CPU while viewing a remote screen, and about 28% less on the host while its screen is scrolling. Memory used for the old size is now released after you shrink the window, switch displays or change the resolution.
- Fixed images copied on a Mac sometimes not reaching the other computer. Memory use also no longer keeps growing after copying or receiving several large images.
- Includes every fix in [1.26.1228 build 1215](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1228-build-1215). When updating from a version before 1.26.1227, also see the two behavior changes in the [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) notes.

We recommend updating both computers and reconnecting. If only one is updated, connecting, pasting and file transfer still work, but transfers and pasting reach full speed only when both are updated. The slow network improvements come from the host, and the savings while viewing come from the viewer.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

These figures come from measurements on macOS and simulated networks carrying real WebRTC connections. They have not been verified on real slow networks, Wi-Fi roaming or real local networks. Known trade-offs: when bandwidth is short the picture takes priority, so pasting files at the same time can take about twice as long on 6–20 Mbps connections with small buffers; and when another program is uploading heavily, the picture gives up part of the bandwidth. The Windows and Linux versions were only confirmed to build and package, not tested on real hardware. Full screen and 120 Hz displays on macOS have not been verified either. Details (Traditional Chinese): [behavior on unstable or slow networks](https://github.com/VaderChen/YourDesk/blob/1.26.1230-build-1446/docs/PACKET-LOSS-2026-12-25.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- 低速なネットワークでも画面が滑らかになりました。回線の帯域が足りないときに画面が何度も止まることがなくなり、操作の遅延も大幅に短くなりました。3～10 Mbps で画面が大きく変化し続ける状況を模擬したテストでは、1 分間の停止が約 25～50 回から 0 回に、遅延が約 0.6～1.3 秒から約 0.1 秒になりました。
- ネットワークが短時間途切れた後の復帰が速くなりました。往復 40 ミリ秒で 1 秒未満の中断を模擬したテストでは、ネットワークの復帰後に画面が更新されるまでの待ち時間が平均約 0.5～1.3 秒から約 0.1～0.6 秒になり、中断中のクリックやキー入力も早く届きます。パケット損失が多いときに、リモート音声が数秒間途切れることもなくなりました。
- リモートファイルの貼り付けを改善しました。ローカルネットワークでは速くなり、1 Gbps を模擬したテストで約 2.6 倍です。低速なネットワークで貼り付けている間に画面が何度も止まることや、貼り付け後しばらく画面が遅くなることもなくなりました。
- ファイル転送が速くなり、消費電力も減りました。1 台のコンピューターでのテストでは約 2 倍の速度で、両側の 1 MB あたりの CPU 使用量は約 6～7 割減りました。5～100 Mbps の回線を模擬したテストでは 1.1～2.4 倍です。
- macOS での CPU とメモリの使用量を減らしました。リモート画面を表示しているときの CPU は約 37～48%、接続先で画面をスクロールしているときの CPU は約 28% 減りました。ウインドウの縮小、ディスプレイの切り替え、解像度の変更の後に、以前のサイズ用のメモリが残らなくなりました。
- Mac でコピーした画像が相手側に届かないことがある問題を修正しました。大きな画像を続けてコピーまたは受信しても、メモリ使用量が増え続けなくなりました。
- [1.26.1228 build 1215](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1228-build-1215) のすべての修正を含みます。1.26.1227 より前のバージョンから更新する場合は、[1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) のリリースノートにある 2 つの動作変更もご確認ください。

両側を更新してから再接続することをおすすめします。片側だけを更新した場合も接続、貼り付け、ファイル転送はできますが、転送と貼り付けの高速化は両側を更新したときに最大になります。低速なネットワークでの画面の改善は接続先側、表示中の省電力化は操作側の更新で有効になります。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以上の数値は、macOS での実測と、実際の WebRTC 接続を使った模擬ネットワークでの結果です。実際の低速なネットワーク、Wi-Fi のローミング、ローカルネットワークではまだ検証していません。既知のトレードオフとして、帯域が足りないときは画面を優先するため、バッファーの小さい 6～20 Mbps の回線では、同時に行うファイルの貼り付けに約 2 倍の時間がかかることがあります。また、ほかのプログラムが大量にアップロードしているときは、画面が帯域の一部を譲ります。Windows 版と Linux 版はビルドとパッケージ化のみを確認し、実機ではテストしていません。macOS のフルスクリーンと 120 Hz ディスプレイも未検証です。詳細（繁体字中国語）は[不安定または低速なネットワークでの動作](https://github.com/VaderChen/YourDesk/blob/1.26.1230-build-1446/docs/PACKET-LOSS-2026-12-25.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 느린 네트워크에서 화면이 더 부드러워졌습니다. 회선 대역폭이 부족해도 화면이 반복해서 멈추지 않으며 조작 지연도 크게 줄었습니다. 3~10Mbps에서 화면이 계속 크게 바뀌는 상황을 모의한 테스트에서 1분간 멈춤이 약 25~50회에서 0회로, 지연이 약 0.6~1.3초에서 약 0.1초로 줄었습니다.
- 네트워크가 잠시 끊긴 뒤 더 빨리 복구됩니다. 왕복 40밀리초에서 1초 미만의 중단을 모의한 테스트에서 네트워크가 복구된 뒤 화면이 갱신될 때까지의 대기 시간이 평균 약 0.5~1.3초에서 약 0.1~0.6초로 줄었고, 중단된 동안의 클릭과 키 입력도 더 빨리 전달됩니다. 패킷 손실이 많을 때 원격 오디오가 몇 초씩 끊기지도 않습니다.
- 원격 파일 붙여넣기를 개선했습니다. 로컬 네트워크에서 더 빨라져 1Gbps를 모의한 테스트에서 약 2.6배입니다. 느린 네트워크에서 붙여넣는 동안 화면이 반복해서 멈추거나, 붙여넣은 뒤 한동안 화면이 느려지는 문제도 없어졌습니다.
- 파일 전송이 더 빠르고 전력을 덜 사용합니다. 컴퓨터 한 대에서 테스트한 결과 약 2배 빨랐고, 양쪽의 1MB당 CPU 사용량이 약 60~70% 줄었습니다. 5~100Mbps 회선을 모의한 테스트에서는 1.1~2.4배 빨랐습니다.
- macOS에서 CPU와 메모리를 덜 사용합니다. 원격 화면을 볼 때 CPU가 약 37~48%, 호스트에서 화면을 스크롤할 때 약 28% 줄었습니다. 창을 줄이거나 디스플레이를 전환하거나 해상도를 바꾼 뒤 이전 크기에 쓰던 메모리가 남지 않습니다.
- Mac에서 복사한 이미지가 상대 컴퓨터에 전달되지 않는 경우가 있던 문제를 수정했습니다. 큰 이미지를 연속으로 복사하거나 받아도 메모리 사용량이 계속 늘지 않습니다.
- [1.26.1228 build 1215](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1228-build-1215)의 모든 수정 사항을 포함합니다. 1.26.1227 이전 버전에서 업데이트하는 경우 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 릴리스 노트의 두 가지 동작 변경도 확인하세요.

양쪽을 모두 업데이트한 뒤 다시 연결하는 것을 권장합니다. 한쪽만 업데이트해도 연결, 붙여넣기, 파일 전송은 계속 사용할 수 있지만 전송과 붙여넣기의 속도 향상은 양쪽을 모두 업데이트해야 온전히 적용됩니다. 느린 네트워크의 화면 개선은 호스트를, 화면을 볼 때의 절전은 조작하는 쪽을 업데이트하면 적용됩니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

위 수치는 macOS에서 측정한 값과 실제 WebRTC 연결을 사용한 모의 네트워크의 결과입니다. 실제 느린 네트워크, Wi-Fi 로밍, 로컬 네트워크에서는 아직 검증하지 않았습니다. 알려진 절충점으로, 대역폭이 부족하면 화면을 우선하므로 버퍼가 작은 6~20Mbps 회선에서는 동시에 진행하는 파일 붙여넣기가 약 두 배 오래 걸릴 수 있습니다. 다른 프로그램이 대량으로 업로드할 때는 화면이 대역폭 일부를 양보합니다. Windows와 Linux 버전은 빌드와 패키징만 확인했고 실기기에서 테스트하지 않았습니다. macOS의 전체 화면과 120Hz 디스플레이도 아직 검증하지 않았습니다. 자세한 내용(번체 중국어)은 [불안정하거나 느린 네트워크에서의 동작](https://github.com/VaderChen/YourDesk/blob/1.26.1230-build-1446/docs/PACKET-LOSS-2026-12-25.md)을 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
