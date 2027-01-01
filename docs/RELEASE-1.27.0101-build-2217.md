## 繁體中文

- 路由器或無線基地台擋住某一條連線時，畫面、檔案與命令列約 1 秒後自動繼續，不再停住直到斷線。
- 連線看似正常、資料卻送不到時，約 2 秒就改走其他路徑；原本會停住約 40 秒後斷線。兩端都要更新。
- 連線途中對外位址改變（例如路由器重新撥號）時，停頓由 5～8 秒縮短為 0.5～2.3 秒。如果對方的路由器不接受新位址，也會在 12～14 秒內自動重新連線，原本約需 33 秒。
- 連線途中延遲變長時，畫面不再愈來愈落後：在單程延遲 280 毫秒的模擬線路上，95% 的時間落後不超過 0.6 秒，原本為 7.2 秒。自動重新連線也會在網路恢復後立即接上。
- 連線中但畫面沒有變化時，兩端的 CPU 用量約減半。這時標題列的 FPS 會由約 3 變為 1，屬於正常。
- 主視窗開著但閒置時，CPU 用量少約 85%。在 macOS 關閉主視窗、只留在選單列 5 分鐘後，記憶體由約 103 降為 69 MB。
- macOS 觀看遠端畫面時，記憶體合計由約 260 降為 196 MB。這次包含標題列使用的系統網頁程序，上一版說明的數字沒有計入。
- 修正在斷線或重新連線的畫面中，連線視窗收到系統的結束要求時不會關閉的問題。
- 包含 [1.26.1231 build 1839](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1231-build-1839) 的所有修正。從 1.26.1227 之前的版本更新時，請一併參考 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 說明中的兩項行為改變。

建議兩端都更新並重新連線，新舊版本之間仍可互相連線。連線改道與延遲變長的改善大多在被控端，更快重新連線與觀看時的記憶體在檢視端。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以上數字來自 macOS 實測與模擬的網路環境；連線被擋住的情況另外在實際的無線網路上驗證。尚未讓路由器實際重新撥號，也尚未在兩個不同的網路之間、無線網路漫遊、真正的睡眠喚醒與長時間的跨網路連線驗證。本版沿用修改過的繪圖引擎與網路函式庫，加密方式不變，原始碼與授權隨專案提供。Windows 與 Linux 只確認可以建置與封裝，沒有在實機測試；macOS 13、全螢幕與 120 Hz 螢幕也尚未驗證。Android 的改善尚未包含在本版。詳見[連線改道](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/NETWORK-SWITCH-2026-12-25.md)、[CPU 用量](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/CPU-USAGE-2026-12-29.md)與 [macOS 檢視端](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/VIEWER-REDRAW-2026-12-25.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- When a router or Wi-Fi access point blocks a single connection, the picture, file transfers and command line continue automatically after about 1 second instead of freezing until they disconnect.
- When a connection looks fine but data does not get through, YourDesk switches to another path in about 2 seconds. Previously it froze for about 40 seconds and then disconnected. Both computers must be updated.
- When the public address changes during a session (for example, when a router redials), the pause is now 0.5–2.3 seconds instead of 5–8. If the other router does not accept the new address, YourDesk reconnects automatically within 12–14 seconds instead of about 33.
- The picture no longer falls further and further behind when latency rises during a session: on a simulated link with 280 ms one-way delay, it stayed within 0.6 seconds 95% of the time, compared with 7.2 seconds before. Automatic reconnection also completes as soon as the network is back.
- While connected with a still picture, both computers use about half the CPU. The FPS in the title bar then shows 1 instead of about 3, which is normal.
- With the main window open but idle, CPU use is about 85% lower. On macOS, five minutes after you close the main window and leave YourDesk in the menu bar, memory drops from about 103 to 69 MB.
- Viewing a remote screen on macOS uses less memory: about 196 MB in total instead of 260 MB. This includes the system web process used for the title bar, which the figures in the previous release notes left out.
- Fixed the remote window not closing when the system asked it to quit while it was disconnected or reconnecting.
- Includes every fix in [1.26.1231 build 1839](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1231-build-1839). When updating from a version before 1.26.1227, also see the two behavior changes in the [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) notes.

We recommend updating both computers and reconnecting; old and new versions can still connect to each other. Most improvements to switching paths and rising latency come from the host. Faster reconnection and lower memory while viewing come from the viewer.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

These figures come from measurements on macOS and simulated networks; blocked connections were also verified on a real Wi-Fi network. Not yet verified: an actual router redial, connections between two different networks, Wi-Fi roaming, real sleep and wake, and long sessions across networks. This version still uses modified graphics and network libraries; encryption is unchanged, and their source code and licenses are included in the project. The Windows and Linux versions were only confirmed to build and package, not tested on real hardware. macOS 13, full screen and 120 Hz displays have not been verified either. Improvements to the Android app are not part of this release. Details (Traditional Chinese): [switching paths](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/NETWORK-SWITCH-2026-12-25.md), [CPU use](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/CPU-USAGE-2026-12-29.md) and [the macOS viewer](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/VIEWER-REDRAW-2026-12-25.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- ルーターや Wi-Fi アクセスポイントが 1 つの接続だけを遮断した場合、画面、ファイル転送、コマンドラインは約 1 秒後に自動で再開します。切断されるまで止まり続けることはなくなりました。
- 接続は正常に見えるのにデータが届かない場合、約 2 秒で別の経路に切り替わります。これまでは約 40 秒止まった後に切断されていました。両側の更新が必要です。
- 接続中にグローバルアドレスが変わった場合（ルーターの再接続など）の停止時間が、5～8 秒から 0.5～2.3 秒になりました。相手側のルーターが新しいアドレスを受け付けない場合も、約 33 秒ではなく 12～14 秒で自動的に再接続します。
- 接続中に遅延が大きくなっても、画面の遅れが増え続けなくなりました。片道 280 ミリ秒の遅延を模擬した回線では、全体の 95% の時間で遅れが 0.6 秒以内に収まりました（以前は 7.2 秒）。自動再接続も、ネットワークの回復後すぐに完了します。
- 接続中に画面の変化がないとき、両側の CPU 使用量が約半分になりました。このときタイトルバーの FPS は約 3 ではなく 1 と表示されますが、正常な動作です。
- メインウィンドウを開いたまま操作していないときの CPU 使用量が約 85% 減りました。macOS では、メインウィンドウを閉じてメニューバーに残してから 5 分後に、メモリが約 103 MB から 69 MB に減ります。
- macOS でリモート画面を表示するときのメモリが、合計で約 260 MB から 196 MB に減りました。今回の数値には、前回のリリースノートでは含めていなかったタイトルバー用のシステムの Web プロセスも含まれます。
- 切断中または再接続中の画面で、システムから終了を求められてもリモートウィンドウが閉じない問題を修正しました。
- [1.26.1231 build 1839](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1231-build-1839) のすべての修正を含みます。1.26.1227 より前のバージョンから更新する場合は、[1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) のリリースノートにある 2 つの動作変更もご確認ください。

両側を更新してから再接続することをおすすめします。新旧のバージョン間でも引き続き接続できます。経路の切り替えと遅延増加に対する改善の多くは接続先側、再接続の高速化と表示中のメモリ削減は操作側の更新で有効になります。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以上の数値は、macOS での実測と模擬ネットワークでの結果です。接続が遮断される状況は、実際の Wi-Fi でも確認しました。実際のルーターの再接続、異なる 2 つのネットワーク間、Wi-Fi のローミング、実際のスリープと復帰、ネットワークをまたぐ長時間の接続ではまだ検証していません。このバージョンでも、変更を加えた描画エンジンとネットワークライブラリを使用しています。暗号化の方式は変わらず、ソースコードとライセンスはプロジェクトに含まれています。Windows 版と Linux 版はビルドとパッケージ化のみを確認し、実機ではテストしていません。macOS 13、フルスクリーン、120 Hz ディスプレイも未検証です。Android アプリの改善はこのリリースに含まれていません。詳細（繁体字中国語）は[経路の切り替え](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/NETWORK-SWITCH-2026-12-25.md)、[CPU 使用量](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/CPU-USAGE-2026-12-29.md)、[macOS ビューアー](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/VIEWER-REDRAW-2026-12-25.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 공유기나 Wi-Fi 액세스 포인트가 연결 하나를 차단해도 화면, 파일 전송, 명령줄이 약 1초 뒤 자동으로 이어집니다. 더 이상 연결이 끊길 때까지 멈춰 있지 않습니다.
- 연결은 정상으로 보이지만 데이터가 도착하지 않을 때 약 2초 만에 다른 경로로 전환합니다. 이전에는 약 40초 동안 멈춘 뒤 연결이 끊겼습니다. 양쪽을 모두 업데이트해야 합니다.
- 연결 중에 공인 주소가 바뀌는 경우(예: 공유기 재접속)의 멈춤이 5~8초에서 0.5~2.3초로 줄었습니다. 상대방 공유기가 새 주소를 받아들이지 않아도 약 33초가 아니라 12~14초 안에 자동으로 다시 연결됩니다.
- 연결 중에 지연이 커져도 화면이 점점 더 뒤처지지 않습니다. 편도 지연 280밀리초를 모의한 회선에서 전체 시간의 95% 동안 0.6초 이내를 유지했습니다(이전에는 7.2초). 자동 재연결도 네트워크가 회복되면 바로 완료됩니다.
- 연결 중에 화면 변화가 없으면 양쪽의 CPU 사용량이 약 절반으로 줄어듭니다. 이때 제목 표시줄의 FPS가 약 3이 아니라 1로 표시되며 이는 정상입니다.
- 기본 창을 열어 둔 채 사용하지 않을 때의 CPU 사용량이 약 85% 줄었습니다. macOS에서는 기본 창을 닫고 메뉴 막대에 둔 지 5분이 지나면 메모리가 약 103MB에서 69MB로 줄어듭니다.
- macOS에서 원격 화면을 볼 때의 메모리가 합계 약 260MB에서 196MB로 줄었습니다. 이번 수치에는 지난 릴리스 노트에서 제외했던 제목 표시줄용 시스템 웹 프로세스가 포함됩니다.
- 연결이 끊겼거나 다시 연결하는 화면에서 시스템이 종료를 요청해도 원격 창이 닫히지 않던 문제를 수정했습니다.
- [1.26.1231 build 1839](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1231-build-1839)의 모든 수정 사항을 포함합니다. 1.26.1227 이전 버전에서 업데이트하는 경우 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 릴리스 노트의 두 가지 동작 변경도 확인하세요.

양쪽을 모두 업데이트한 뒤 다시 연결하는 것을 권장합니다. 새 버전과 이전 버전은 계속 서로 연결할 수 있습니다. 경로 전환과 지연 증가에 대한 개선은 대부분 호스트를, 더 빠른 재연결과 화면을 볼 때의 메모리 절감은 조작하는 쪽을 업데이트하면 적용됩니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

위 수치는 macOS에서의 측정과 모의 네트워크의 결과이며, 연결이 차단되는 상황은 실제 Wi-Fi에서도 확인했습니다. 실제 공유기 재접속, 서로 다른 두 네트워크 간의 연결, Wi-Fi 로밍, 실제 잠자기와 깨어나기, 네트워크를 넘는 장시간 연결에서는 아직 검증하지 않았습니다. 이 버전도 수정한 그래픽 엔진과 네트워크 라이브러리를 사용합니다. 암호화 방식은 바뀌지 않았으며 소스 코드와 라이선스는 프로젝트에 포함되어 있습니다. Windows와 Linux 버전은 빌드와 패키징만 확인했고 실기기에서 테스트하지 않았습니다. macOS 13, 전체 화면, 120Hz 디스플레이도 아직 검증하지 않았습니다. Android 앱의 개선 사항은 이번 릴리스에 포함되지 않습니다. 자세한 내용(번체 중국어)은 [경로 전환](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/NETWORK-SWITCH-2026-12-25.md), [CPU 사용량](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/CPU-USAGE-2026-12-29.md), [macOS 뷰어](https://github.com/VaderChen/YourDesk/blob/1.27.0101-build-2217/docs/VIEWER-REDRAW-2026-12-25.md)를 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
