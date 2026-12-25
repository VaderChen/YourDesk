## 繁體中文

- 操作 macOS 被控端更順暢：打字與捲動時不再反覆重送整張畫面，流量大幅減少，網路較慢時延遲降低最明顯。
- 命令列視窗在高延遲網路上的輸入與大量輸出明顯加快；檔案視窗上傳，以及在 Mac 貼上遠端檔案也更快。
- 建立連線與斷線後重新連線的等待時間縮短。
- macOS 的記憶體與背景 CPU 用量降低，遠端畫面靜止或沒有聲音時差異最大。使用 Core ML 畫面增強時記憶體大幅減少，畫面靜止時不再變模糊。
- 修正在 Mac 貼上遠端檔案途中斷線時，不完整的檔案可能被當成複製成功。
- 修正關閉「顯示使用提示」後仍出現提示泡泡、「介面風格」沒有套用到遠端桌面工具列與檔案視窗，以及 macOS 27 選單列看不到 YourDesk 圖示。
- macOS 自動更新後，若新版無法啟動，會自動還原成原本的版本。

請更新被控端並重新連線，連線端建議一併更新。任一端是前一版時仍可互相連線：操作順暢度只需更新被控端，命令列視窗的改善需要兩端都更新，自動還原從安裝本版後的下一次更新開始生效。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以下均在 macOS 測得，數字會因硬體、網路與畫面內容而異。模擬 3 Mbps 網路打字時，畫面延遲中位數由 489 ms 降至 36 ms；實際桌面以 HEVC 串流時，流量由約 1.9 Mbps 降至 0.35 Mbps。往返延遲 40 ms 時，命令列單鍵回應由 108 ms 降至 55 ms。使用 Core ML 增強且視窗不需放大時，記憶體由約 560 MB 降至 310 MB。尚未在 Windows 與 Android 實機、實際 Wi-Fi 切換、休眠喚醒及跨網路環境驗證；macOS 登入前服務更新後，在登入畫面的運作也尚未驗證。Windows 硬體編碼沿用原本的重送方式。詳見[重送完整畫面的規則](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/KEYFRAME-SCHEDULE-2026-12-25.md)、[整體結構檢視](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/STRUCTURE-REVIEW-2026-12-25.md)、[檔案傳輸速度](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md)與[建立與結束連線的時間](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/CONNECT-TIME-2026-12-25.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Controlling a macOS host feels smoother: typing and scrolling no longer resend the whole screen over and over. Traffic drops sharply, and slower networks see the biggest cut in delay.
- On high-latency networks, typing and large output in the command-line window are much faster. Uploads in the file transfer window and pasting remote files on a Mac are faster too.
- Connecting, and reconnecting after a network drop, takes less time.
- macOS uses less memory and background CPU, most noticeably when the remote screen is still or silent. Core ML enhancement needs far less memory and no longer turns blurry on a still screen.
- Fixed incomplete files being treated as copied when the connection drops while pasting remote files on a Mac.
- Fixed tooltips still appearing after turning off “Show usage tips”, the “Appearance” setting not applying to the remote toolbar and file window, and the YourDesk menu bar icon missing on macOS 27.
- After an automatic update on macOS, the previous version is restored if the new one fails to start.

Update the host, then reconnect. We recommend updating the viewer too. Either side still works with the previous version. Smoother control only needs an updated host, the command-line improvements need both sides, and automatic restore applies from the next update after installing this version.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

All figures below were measured on macOS and vary with hardware, network and content. When typing over a simulated 3 Mbps link, median screen delay fell from 489 to 36 ms. Streaming a real desktop with HEVC dropped from about 1.9 to 0.35 Mbps. With a 40 ms round trip, command-line key response fell from 108 to 55 ms. With Core ML enhancement in a window that needs no enlargement, memory fell from about 560 to 310 MB. Windows and Android hardware, real Wi-Fi switching, sleep/wake and connections across networks remain unverified, as does the macOS pre-login service at the login screen after updating. Windows hardware encoding keeps its previous resend behavior. Details (Traditional Chinese): [resending full frames](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/KEYFRAME-SCHEDULE-2026-12-25.md), [structure review](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/STRUCTURE-REVIEW-2026-12-25.md), [file transfer speed](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md) and [connection times](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/CONNECT-TIME-2026-12-25.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- macOS の接続先の操作がより滑らかになりました。入力やスクロールのたびに画面全体を繰り返し送り直さなくなり、通信量が大きく減ります。低速な回線ほど遅延が短くなります。
- 遅延の大きいネットワークで、コマンドラインウィンドウの入力と大量の出力が大幅に速くなりました。ファイル転送ウィンドウのアップロードと、Mac でのリモートファイルの貼り付けも速くなりました。
- 接続の確立と、回線切断後の再接続にかかる時間を短縮しました。
- macOS のメモリ使用量とバックグラウンドの CPU 使用量を減らしました。リモート画面が静止しているときや無音のときに特に効果があります。Core ML の画質向上はメモリ使用量が大幅に減り、静止画面でぼやけなくなりました。
- Mac でリモートファイルを貼り付けている途中に接続が切れると、不完全なファイルがコピー成功として扱われることがある問題を修正しました。
- 「操作ヒントを表示」をオフにしても吹き出しが表示される問題、「外観」の設定がリモートのツールバーとファイルウィンドウに反映されない問題、macOS 27 のメニューバーに YourDesk のアイコンが表示されない問題を修正しました。
- macOS の自動更新後に新しいバージョンが起動できない場合、元のバージョンへ自動的に戻します。

接続先を更新してから再接続してください。表示側の更新も推奨します。どちらか一方が前のバージョンでも接続できます。操作の滑らかさは接続先の更新だけで改善し、コマンドラインの改善には両側の更新が必要です。自動復元は、このバージョンをインストールした後の次回更新から有効になります。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以下はすべて macOS での測定値で、ハードウェア、ネットワーク、画面の内容によって変わります。3 Mbps の模擬ネットワークで文字を入力した場合、画面の遅延の中央値は 489 ms から 36 ms に短縮しました。実際のデスクトップを HEVC でストリーミングした場合、通信量は約 1.9 Mbps から 0.35 Mbps に減りました。往復 40 ms の環境では、コマンドラインの 1 キーの応答が 108 ms から 55 ms に短縮しました。Core ML の画質向上を使い、ウィンドウの拡大が不要な場合、メモリ使用量は約 560 MB から 310 MB に減りました。Windows と Android の実機、実際の Wi-Fi 切り替え、スリープ復帰、異なるネットワーク間での検証は未実施です。更新後の macOS ログイン前サービスのログイン画面での動作も未検証です。Windows のハードウェアエンコードは従来の再送方式のままです。詳細（繁体字中国語）は[画面全体の再送](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/KEYFRAME-SCHEDULE-2026-12-25.md)、[全体構造の見直し](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/STRUCTURE-REVIEW-2026-12-25.md)、[ファイル転送速度](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md)、[接続の確立と終了にかかる時間](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/CONNECT-TIME-2026-12-25.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- macOS 호스트를 더 부드럽게 조작할 수 있습니다. 입력하거나 스크롤할 때 전체 화면을 반복해서 다시 보내지 않아 트래픽이 크게 줄고, 느린 네트워크일수록 지연이 많이 줄어듭니다.
- 지연이 큰 네트워크에서 명령줄 창의 입력과 대량 출력이 훨씬 빨라졌습니다. 파일 전송 창의 업로드와 Mac에서 원격 파일을 붙여 넣는 속도도 빨라졌습니다.
- 연결할 때와 네트워크가 끊긴 뒤 다시 연결할 때 기다리는 시간이 줄었습니다.
- macOS의 메모리와 백그라운드 CPU 사용량을 줄였으며, 원격 화면이 정지해 있거나 소리가 없을 때 차이가 가장 큽니다. Core ML 화질 향상은 메모리를 훨씬 적게 사용하고, 정지 화면에서 더 이상 흐려지지 않습니다.
- Mac에서 원격 파일을 붙여 넣는 도중 연결이 끊기면 불완전한 파일이 복사에 성공한 것으로 처리될 수 있던 문제를 수정했습니다.
- “사용 도움말 표시”를 꺼도 말풍선이 표시되던 문제, “화면 스타일” 설정이 원격 도구 모음과 파일 창에 적용되지 않던 문제, macOS 27 메뉴 막대에 YourDesk 아이콘이 보이지 않던 문제를 수정했습니다.
- macOS에서 자동 업데이트한 뒤 새 버전을 시작할 수 없으면 이전 버전으로 자동 복원합니다.

호스트를 업데이트한 다음 다시 연결하세요. 뷰어도 함께 업데이트하는 것이 좋습니다. 한쪽이 이전 버전이어도 연결할 수 있습니다. 부드러운 조작은 호스트만 업데이트하면 되고, 명령줄 개선은 양쪽 모두 업데이트해야 합니다. 자동 복원은 이 버전을 설치한 뒤의 다음 업데이트부터 적용됩니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

아래 수치는 모두 macOS에서 측정했으며 하드웨어, 네트워크, 화면 내용에 따라 달라집니다. 3 Mbps 모의 네트워크에서 입력할 때 화면 지연의 중앙값은 489 ms에서 36 ms로 줄었습니다. 실제 데스크톱을 HEVC로 스트리밍할 때 트래픽은 약 1.9 Mbps에서 0.35 Mbps로 줄었습니다. 왕복 40 ms 환경에서 명령줄의 키 응답은 108 ms에서 55 ms로 줄었습니다. Core ML 화질 향상을 사용하고 창을 확대할 필요가 없을 때 메모리 사용량은 약 560 MB에서 310 MB로 줄었습니다. Windows와 Android 실기기, 실제 Wi-Fi 전환, 절전 복귀, 서로 다른 네트워크 간 연결은 아직 검증하지 않았습니다. 업데이트 후 macOS 로그인 전 서비스가 로그인 화면에서 작동하는지도 검증하지 않았습니다. Windows 하드웨어 인코딩은 기존 재전송 방식을 유지합니다. 자세한 내용(번체 중국어)은 [전체 화면 재전송](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/KEYFRAME-SCHEDULE-2026-12-25.md), [전체 구조 검토](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/STRUCTURE-REVIEW-2026-12-25.md), [파일 전송 속도](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md), [연결 및 종료 시간](https://github.com/VaderChen/YourDesk/blob/1.26.1225-build-1900/docs/CONNECT-TIME-2026-12-25.md)을 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
