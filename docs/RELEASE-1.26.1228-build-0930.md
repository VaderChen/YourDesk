## 繁體中文

- 修正跨網路連線時畫面長時間停住的問題：目前的網路路徑大量遺失封包，或只有單一方向不通時，會自動改走另一條可用的路徑。命令列、檔案傳輸與剪貼簿共用同一條連線，也會一起恢復。
- 停住後重新連線更快：連線剛建立時遇到封包遺失，也能改走另一條路徑，不必等候很久或反覆重試。
- 包含 [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) 的所有改善：畫面更快、流量更低、檔案傳輸更快，以及剪貼簿、遠端聲音與重新連線的修正。從更早的版本更新時，請一併參考該版說明中的兩項行為改變。

請更新兩端並重新連線。只更新被控端時，第一項修正已可生效（連線端須為 1.26.1226 或更新的版本），但兩端都更新時恢復較快；第二項需要兩端都更新。任一端是前一版時仍可互相連線。Android 連線端尚未支援這兩項修正。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以下均為 macOS 上的模擬測試，兩端各有兩個網路位址。被控端送出的封包遺失 88% 時，恢復時間的中位數由約 27 秒降為約 3 秒（最長 7 秒）；只更新被控端時約 7 秒（最長約 8 秒）；原本有時 60 秒內都沒有恢復。只有一條可用路徑，或所有路徑都經過同一段有問題的網路時，無法改善；封包遺失本身仍會發生，每次仍會短暫停頓。尚未在實際發生問題的網路上驗證。Windows 版只確認可以建置與封裝，沒有在實機測試；也尚未在實際切換 Wi-Fi、拔除網路線及休眠喚醒的情況下驗證。詳見[改走另一條網路路徑](https://github.com/VaderChen/YourDesk/blob/1.26.1228-build-0930/docs/NETWORK-SWITCH-2026-12-25.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Fixed the picture freezing for a long time on connections across networks. When the current network path loses many packets, or works in only one direction, the session now moves to another available path on its own. The command line, file transfers and the clipboard share the same connection and recover with it.
- Faster reconnecting after a freeze: if packets are lost while a connection is being set up, it can now move to another path instead of waiting a long time or retrying repeatedly.
- Includes everything in [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720): faster pictures, lower data use, faster file transfers, and fixes for the clipboard, remote audio and reconnecting. When updating from an earlier version, also see the two behavior changes described in those notes.

Update both sides, then reconnect. The first fix already works with only the host updated, provided the viewer is 1.26.1226 or later, but recovery is faster with both updated. The second needs both sides updated. Either side still works with the previous version. Android viewers do not support these two fixes yet.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

All figures below come from simulated tests on macOS, with two network addresses on each side. With 88% of the host's packets lost, the median recovery time fell from about 27 seconds to about 3 seconds (7 at most), or about 7 seconds (about 8 at most) with only the host updated. Previously, some sessions did not recover within 60 seconds. This cannot help when only one path is available or every path crosses the same faulty network. The packet loss itself still occurs, so each case still causes a brief pause. The fixes have not yet been verified on the real network where the problem occurred. The Windows version was only confirmed to build and package, not tested on real hardware. Switching Wi-Fi, unplugging a real network cable and sleep/wake also remain unverified. Details (Traditional Chinese): [moving to another network path](https://github.com/VaderChen/YourDesk/blob/1.26.1228-build-0930/docs/NETWORK-SWITCH-2026-12-25.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- 異なるネットワーク間の接続で、画面が長時間止まる問題を修正しました。使用中の経路で多くのパケットが失われたり、片方向しか通じなくなったりした場合に、利用できる別の経路へ自動的に切り替えます。コマンドライン、ファイル転送、クリップボードも同じ接続を使うため、一緒に復旧します。
- 停止後の再接続が速くなりました。接続の確立中にパケットが失われた場合も別の経路へ切り替えられるため、長く待ったり何度も再試行したりする必要が減ります。
- [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720) のすべての改善を含みます。画面表示とファイル転送の高速化、通信量の削減、クリップボード・リモート音声・再接続の修正などです。それより前のバージョンから更新する場合は、同リリースノートの 2 つの動作変更もご確認ください。

両側を更新してから再接続してください。1 つ目の修正は接続先だけの更新でも有効です（操作側は 1.26.1226 以降が必要）が、両側を更新すると復旧が速くなります。2 つ目には両側の更新が必要です。どちらか一方が前のバージョンでも接続できます。Android の操作側はこの 2 つの修正にまだ対応していません。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以下はすべて macOS でのシミュレーションの結果で、両側にそれぞれ 2 つのネットワークアドレスがある条件です。接続先が送るパケットの 88% が失われる場合、復旧時間の中央値は約 27 秒から約 3 秒（最長 7 秒）に短縮しました。接続先だけを更新した場合は約 7 秒（最長約 8 秒）です。以前は 60 秒以内に復旧しないこともありました。利用できる経路が 1 つだけの場合や、すべての経路が同じ問題のあるネットワークを通る場合は改善できません。パケットの損失そのものは引き続き起こるため、そのたびに短い停止は残ります。実際に問題が起きたネットワークではまだ検証していません。Windows 版はビルドとパッケージ化のみを確認し、実機ではテストしていません。実際の Wi-Fi の切り替え、ケーブルの抜き差し、スリープ復帰も未検証です。詳細（繁体字中国語）は[別の経路への切り替え](https://github.com/VaderChen/YourDesk/blob/1.26.1228-build-0930/docs/NETWORK-SWITCH-2026-12-25.md)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 서로 다른 네트워크 간 연결에서 화면이 오래 멈추던 문제를 수정했습니다. 사용 중인 네트워크 경로에서 패킷이 많이 손실되거나 한쪽 방향만 통할 때, 사용할 수 있는 다른 경로로 자동 전환합니다. 명령줄, 파일 전송, 클립보드도 같은 연결을 사용하므로 함께 복구됩니다.
- 멈춘 뒤 재연결이 빨라졌습니다. 연결을 설정하는 동안 패킷이 손실되어도 다른 경로로 전환할 수 있어, 오래 기다리거나 여러 번 다시 시도할 일이 줄어듭니다.
- [1.26.1227 build 1720](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1227-build-1720)의 모든 개선 사항을 포함합니다. 더 빠른 화면과 파일 전송, 데이터 사용량 감소, 클립보드·원격 오디오·재연결 문제 수정 등이 있습니다. 그보다 이전 버전에서 업데이트하는 경우 해당 릴리스 노트의 두 가지 동작 변경도 확인하세요.

양쪽을 모두 업데이트한 다음 다시 연결하세요. 첫 번째 수정은 호스트만 업데이트해도 적용되지만(조작하는 쪽은 1.26.1226 이상이어야 함), 양쪽을 업데이트하면 더 빨리 복구됩니다. 두 번째 수정은 양쪽 모두 업데이트해야 합니다. 한쪽이 이전 버전이어도 연결할 수 있습니다. Android Viewer는 아직 이 두 가지 수정을 지원하지 않습니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

아래 수치는 모두 macOS에서 양쪽에 네트워크 주소가 두 개씩 있는 조건으로 시뮬레이션한 결과입니다. 호스트가 보내는 패킷의 88%가 손실될 때 복구 시간의 중앙값은 약 27초에서 약 3초(최대 7초)로 줄었고, 호스트만 업데이트한 경우에는 약 7초(최대 약 8초)였습니다. 이전에는 60초 안에 복구되지 않는 경우도 있었습니다. 사용할 수 있는 경로가 하나뿐이거나 모든 경로가 문제가 있는 같은 네트워크를 지나는 경우에는 개선되지 않습니다. 패킷 손실 자체는 계속 발생하므로 그때마다 잠시 멈출 수 있습니다. 실제로 문제가 발생한 네트워크에서는 아직 검증하지 않았습니다. Windows 버전은 빌드와 패키징만 확인했으며 실기기에서 테스트하지 않았습니다. 실제 Wi-Fi 전환, 네트워크 케이블 분리, 절전 복귀도 아직 검증하지 않았습니다. 자세한 내용(번체 중국어)은 [다른 네트워크 경로로 전환](https://github.com/VaderChen/YourDesk/blob/1.26.1228-build-0930/docs/NETWORK-SWITCH-2026-12-25.md)을 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
