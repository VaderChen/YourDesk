## 繁體中文

- 修正遠端命令列的中文：從 Finder 或登入項目啟動的 Mac 被控端，使用 Bash 時無法輸入中文，`ls` 也以問號顯示中文檔名。沒有語系設定的 Linux 被控端也有類似問題，一併修正。
- 修正 Linux 被控端以 `nohup` 啟動時，關閉命令列視窗後，視窗內正在執行的程式仍留在遠端。
- 包含 [1.26.1226 build 0900](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1226-build-0900) 的所有改善：網路不穩時畫面停頓較少、短暫中斷後自動繼續、小檔案與圖片傳送更快，以及觸控板捲動、遠端聲音與連線的修正。

本版新增的兩項修正只需更新被控端。從 1.26.1225 或更早的版本更新時，建議兩端都更新並重新連線；任一端是前一版時仍可互相連線。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

中文輸入與檔名已在 macOS 27、Debian 12／13、Ubuntu 24.04 與 Alpine 的虛擬終端機測試；`nohup` 的修正在 Debian 12／13 重現並確認。兩者尚未由另一台電腦連線實測。macOS 27 的 Zsh 原本就不受影響；已有語系設定時完全沿用，不會更動。尚未在 Windows 與 Android 實機、實際拔除網路線或切換 Wi-Fi、休眠喚醒及跨網路環境驗證。詳見[結構檢視](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0945/docs/STRUCTURE-REVIEW-2026-12-25.md)；前一版的量測結果與限制見[該版發行說明](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1226-build-0900)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Fixed Chinese and other non-English text in the remote command line. On Mac hosts started from Finder or as a login item, Bash could not accept Chinese input and `ls` showed such file names as question marks. Linux hosts without a locale had similar problems, now fixed as well.
- Fixed programs that were running in a command-line window staying alive on the remote computer after the window was closed, on Linux hosts started with `nohup`.
- Includes everything in [1.26.1226 build 0900](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1226-build-0900): fewer screen freezes on unreliable networks, automatic continuation after brief interruptions, faster transfer of small files and images, and fixes for trackpad scrolling, remote audio and connections.

The two fixes added in this version only need an updated host. When updating from 1.26.1225 or earlier, we recommend updating both sides and reconnecting. Either side still works with the previous version.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

Text input and file names were tested in virtual terminals on macOS 27, Debian 12/13, Ubuntu 24.04 and Alpine. The `nohup` problem was reproduced and confirmed fixed on Debian 12/13. Neither has been tested over a connection from another computer yet. Zsh on macOS 27 was not affected, and an existing locale setting is always left unchanged. Windows and Android hardware, unplugging a real network cable or switching Wi-Fi, sleep/wake and connections across networks remain unverified. Details (Traditional Chinese): [structure review](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0945/docs/STRUCTURE-REVIEW-2026-12-25.md). For the previous version's measurements and limits, see [its release notes](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1226-build-0900). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- リモートのコマンドラインで日本語や中国語などの文字を扱えない問題を修正しました。Finder またはログイン項目から起動した Mac の接続先で Bash を使うと、こうした文字を入力できず、`ls` ではファイル名が疑問符で表示されていました。ロケール設定のない Linux の接続先で起きていた同様の問題も修正しました。
- `nohup` で起動した Linux の接続先で、コマンドラインウィンドウを閉じても、その中で実行中のプログラムがリモート側に残る問題を修正しました。
- [1.26.1226 build 0900](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1226-build-0900) のすべての改善を含みます。不安定なネットワークでの画面の停止の減少、短い切断後の自動再開、小さなファイルや画像の転送の高速化、トラックパッドのスクロール、リモート音声、接続の修正などです。

このバージョンで追加した 2 つの修正は、接続先の更新だけで有効になります。1.26.1225 以前から更新する場合は、両側を更新してから再接続することを推奨します。どちらか一方が前のバージョンでも接続できます。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

文字の入力とファイル名の表示は、macOS 27、Debian 12／13、Ubuntu 24.04、Alpine の仮想端末でテストしました。`nohup` の問題は Debian 12／13 で再現し、修正を確認しました。どちらも別のコンピューターからの接続ではまだ確認していません。macOS 27 の Zsh には元から影響がなく、既存のロケール設定がある場合は変更しません。Windows と Android の実機、実際のケーブルの抜き差しや Wi-Fi の切り替え、スリープ復帰、異なるネットワーク間での検証は未実施です。詳細（繁体字中国語）は[全体構造の見直し](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0945/docs/STRUCTURE-REVIEW-2026-12-25.md)、前のバージョンの測定結果と制限は[そのリリースノート](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1226-build-0900)を参照してください。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 원격 명령줄에서 한글이나 중국어 같은 문자를 처리하지 못하던 문제를 수정했습니다. Finder나 로그인 항목으로 시작한 Mac 호스트에서 Bash를 사용하면 이런 문자를 입력할 수 없었고, `ls`에서는 파일 이름이 물음표로 표시되었습니다. 로캘 설정이 없는 Linux 호스트에서 생기던 비슷한 문제도 수정했습니다.
- `nohup`으로 시작한 Linux 호스트에서 명령줄 창을 닫아도 창에서 실행 중이던 프로그램이 원격 컴퓨터에 남아 있던 문제를 수정했습니다.
- [1.26.1226 build 0900](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1226-build-0900)의 모든 개선 사항을 포함합니다. 불안정한 네트워크에서 화면 멈춤 감소, 잠시 끊긴 뒤 자동으로 이어서 진행, 작은 파일과 이미지 전송 속도 향상, 트랙패드 스크롤·원격 오디오·연결 문제 수정 등이 있습니다.

이 버전에 추가된 두 가지 수정은 호스트만 업데이트하면 됩니다. 1.26.1225 이하에서 업데이트하는 경우 양쪽을 모두 업데이트한 다음 다시 연결하는 것이 좋습니다. 한쪽이 이전 버전이어도 연결할 수 있습니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

문자 입력과 파일 이름 표시는 macOS 27, Debian 12/13, Ubuntu 24.04, Alpine의 가상 터미널에서 테스트했습니다. `nohup` 문제는 Debian 12/13에서 재현하고 수정된 것을 확인했습니다. 둘 다 다른 컴퓨터에서 연결한 상태로는 아직 확인하지 않았습니다. macOS 27의 Zsh는 원래 영향을 받지 않으며, 기존 로캘 설정이 있으면 변경하지 않습니다. Windows와 Android 실기기, 실제 네트워크 케이블 분리나 Wi-Fi 전환, 절전 복귀, 서로 다른 네트워크 간 연결은 아직 검증하지 않았습니다. 자세한 내용(번체 중국어)은 [전체 구조 검토](https://github.com/VaderChen/YourDesk/blob/1.26.1226-build-0945/docs/STRUCTURE-REVIEW-2026-12-25.md)를, 이전 버전의 측정 결과와 제한은 [해당 릴리스 노트](https://github.com/VaderChen/YourDesk/releases/tag/1.26.1226-build-0900)를 참고하세요. 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
