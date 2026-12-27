## 繁體中文

- 連線與畫面更快：第一張畫面更早出現；網路夠快時，切換視窗與捲動等整張更新的畫面也更快送達。
- 流量更低：遠端畫面靜止時大幅減少傳送；在 Mac 上縮小或完全遮住連線視窗時，也會自動降低張數與流量。
- 檔案傳輸更快也更可靠：下載與延遲較高的網路明顯加快；遠端忙碌或網路短暫停頓後會自動繼續；傳送前先檢查剩餘空間。
- 重新連線更快：網路中斷、換到另一個 Wi-Fi 或睡眠後，不再長時間被先前的連線擋住。遠端正由其他裝置連線，或 Mac 尚未允許「輔助使用」時，會直接說明原因。
- 修正剛截圖或複製後立刻貼上，卻貼出舊內容，以及傳送較大內容時貼上沒有反應的問題。
- 修正遠端聲音播放一段時間後斷續或無聲；拔除耳機或切換音效裝置後會自動恢復。
- 命令列與檔案傳輸視窗開啟更快、記憶體用量更少；大量輸出時按 Ctrl+C 後很快停止。
- 修正切換螢幕或觀看範圍後停在舊畫面；被控的 Mac 增減螢幕後，會繼續顯示原本觀看的螢幕。
- 遠端桌面連線或傳檔期間，Mac 與 Windows 電腦不會因閒置而休眠。
- 電腦的時間或時區設錯時仍可連線。
- 可隨機產生連線密碼，並在密碼太簡單時提醒；允許 IP 直連時，也更能防止反覆猜測密碼。
- 程式更新：按「稍後」後不再自動安裝；下載中斷會接續，檢查失敗後約 5 分鐘再試。這些從安裝本版之後的下一次更新起生效。
- AI（MCP）在非英文 Windows 上執行指令時，輸出不再出現亂碼。

請更新兩端並重新連線。任一端是前一版時仍可互相連線：畫面速度、流量與下載速度的改善主要在被控端，聲音與檔案視窗的改善主要在連線端；貼出舊內容的修正、重新連線、拒絕原因、較高延遲網路的傳檔速度，以及遮住視窗時降低流量，需要兩端都更新。

有兩項行為改變：流量上限改以長時間平均計算，畫面閒置後恢復更新的 1 秒內最多可達上限的兩倍；macOS 被控端在遠端桌面連線期間不會因閒置關閉螢幕，閒置觸發的自動鎖定因此延後到連線結束。

提供 macOS Apple Silicon DMG、Windows x64／ARM64 Portable 與服務 ZIP、Linux x64／arm64 CLI Host ZIP 和實驗性 WinPE x64 ZIP。macOS App 與 DMG 均已簽章、公證並附加票證，使用時請允許螢幕錄製及輔助使用。Linux 僅提供命令列 Host；在容器等讀不到硬體識別的環境，以 `-room` 指定裝置 ID 後可使用 IP 直連。

Windows 請完整解壓縮 `-portable.zip` 至可寫入的資料夾，保留 DLL 與授權文件，再執行 `YourDesk.exe`；需要 WebView2 Runtime。只提供 ZIP，沒有 NSIS 安裝 EXE；ZIP 內 EXE 仍未具可信程式碼簽章，可能出現系統警告。`-service.zip` 僅供已授權服務更新。線上 OTA 沿用服務交接；首次安裝或舊服務遷移需管理員授權，本地套件更新受保護服務時也需本次 UAC。首次授權系統操作後，執行期間服務可處理安全桌面，無須同時開啟登入前啟動；未授權的普通 Host 仍無此權限。本版不保證所有驅動上的 UAC 操作已通過實機驗收。舊版若需手動替換檔案，先使用「移除系統服務」再退出 APP；僅關閉登入前啟動或替換 ZIP，不會移除或更新既有服務副本。

Android 沿用 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)。 Android 適用 Android 8.0 以上的 arm64 手機 Viewer。解壓縮 ZIP，再安裝其中正式簽章 APK；沿用相同簽章與 applicationId，可覆蓋更新而不需卸載。`1.26.1003 build 2028` 以前的版本須先手動更新一次；有更新器的版本可在首頁前景閒置時自動檢查及下載，連線或進入背景會停止。安裝仍須使用者及 Android 確認，必要時允許 YourDesk 安裝來源。手機被控、獨立檔案傳輸及 AV1 不在本版 Android 範圍。

以下均為 macOS 上的本機或模擬測試，數字會因硬體、網路與畫面內容而異。1080p 測試畫面靜止時，流量由 5.0 降為 0.4 Mbps；本機連線的第一張畫面由 0.87 秒降為 0.36 秒；模擬 100 Mbps、往返延遲 10 ms 時，600 KB 的畫面由 0.42 秒降為 0.07 秒，約 12 Mbps 以下沒有明顯差別。直接丟棄超速封包的網路，偶爾會有一張畫面較慢，模擬中最長約 2.7 秒。流量的改善尚未用於 Windows 硬體編碼。Windows 版只確認可以建置與封裝，沒有在實機測試；也尚未在實際切換 Wi-Fi、拔除網路線、休眠喚醒及跨網路環境驗證。詳見[結構檢視](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/STRUCTURE-REVIEW-2026-12-25.md)、[流量控制](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/STREAM-RATE-LIMIT.md)、[檔案傳輸速度](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md)與[遠端聲音](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/REMOTE-AUDIO.md)。手機剪貼簿限純文字（32 KiB）。遠端聲音、登入前服務與 WinPE 為實驗性功能。

## English

- Faster connections and pictures: the first picture appears sooner, and on fast enough networks full-screen changes such as switching windows and scrolling arrive much earlier.
- Less data: far less is sent while the remote screen is still. On a Mac, minimizing or fully covering the session window also lowers the frame rate and data use automatically.
- Faster, more reliable file transfers: downloads and transfers over higher-latency networks are clearly faster, transfers continue on their own after the remote computer is busy or the network pauses briefly, and free space is checked before sending.
- Faster reconnecting: after a network drop, a move to another Wi-Fi network or sleep, an earlier session no longer blocks the new one for long. If the remote computer is in use from another device, or a Mac has not allowed Accessibility, the reason is shown right away.
- Fixed pasting right after a screenshot or copy sometimes inserting older content, and pasting having no effect while larger content was being sent.
- Fixed remote audio breaking up or going silent after playing for a while. It now recovers after headphones are unplugged or the audio device changes.
- Command-line and file windows open faster and use less memory. Output stops soon after Ctrl+C, even when there is a lot of it.
- Fixed the picture staying on old content after switching screens or the viewed area. When screens are added to or removed from a Mac host, the session stays on the screen you were viewing.
- Mac and Windows computers no longer go to sleep from inactivity during a remote desktop session or file transfer.
- Connections now work even when a computer's clock or time zone is wrong.
- A connection password can be generated at random, and weak ones trigger a reminder. With direct IP connections allowed, repeated password guessing is also better prevented.
- App updates: choosing “Later” no longer leads to an automatic install, interrupted downloads resume, and a failed check is retried after about 5 minutes. These apply from the next update after installing this version.
- Command output from AI (MCP) tools is no longer garbled on non-English Windows.

Update both sides, then reconnect. Either side still works with the previous version. Picture speed, data use and download speed improve mainly with an updated host; audio and the file window mainly with an updated viewer. The fix for pasting older content, faster reconnecting, refusal reasons, faster transfers on higher-latency networks and lower data use for covered windows need both sides updated.

Two behaviors have changed. The bitrate limit is now a long-term average: in the first second after the screen has been idle, up to twice the limit may be sent. During a remote desktop session, a macOS host no longer turns off its display from inactivity, so automatic locking triggered by inactivity is postponed until the session ends.

Downloads include a signed, notarized and stapled macOS Apple Silicon DMG and app, Windows x64/ARM64 Portable and service ZIPs, Linux x64/arm64 CLI Host ZIPs and an experimental WinPE x64 ZIP. Allow Screen Recording and Accessibility on macOS. Linux supports the command-line Host only; where no hardware ID can be read, such as in containers, direct IP connections now work once you set a device ID with `-room`.

On Windows, extract the entire `-portable.zip` into a writable folder, retain the DLLs and licenses, and run `YourDesk.exe`. WebView2 Runtime is required. Only ZIPs are published, without an NSIS installer; the EXEs still lack trusted code signing and may trigger system warnings. `-service.zip` is for authorized service updates only. Online OTA retains service handoff. Initial installation or legacy migration needs administrator approval; updating a protected service from a local package also needs UAC approval for that update. Once system control is authorized, a runtime service can handle the secure desktop without enabling pre-login startup; an unprivileged Host cannot. This does not establish successful UAC operation on every driver. Before manually replacing an older installation, remove the system service and quit the app. Disabling pre-login startup or replacing ZIP files alone does not remove or update an existing service copy.

Android remains at [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip). Android is a phone Viewer for arm64 devices running Android 8.0 or later. Extract the ZIP and install the officially signed APK. The signing identity and applicationId are unchanged, allowing an in-place update without uninstalling. Versions before `1.26.1003 build 2028` need one manual upgrade. Versions with the updater check and download while the home screen is idle in the foreground; connecting or backgrounding stops this work. Installation still requires user and Android confirmation; allow YourDesk as an installation source if requested. Phone hosting, dedicated file transfer and AV1 are not included on Android.

All figures below come from local or simulated tests on macOS and vary with hardware, network and content. With a still 1080p test screen, data use fell from 5.0 to 0.4 Mbps. The first picture on a local connection fell from 0.87 to 0.36 seconds. On a simulated 100 Mbps network with a 10 ms round trip, a 600 KB picture fell from 0.42 to 0.07 seconds; below about 12 Mbps there is no clear difference. On networks that simply drop traffic above their speed, a single picture may occasionally take longer, up to about 2.7 seconds in simulations. The lower data use does not apply to Windows hardware encoding yet. The Windows version was only confirmed to build and package, not tested on real hardware. Switching Wi-Fi, unplugging a real network cable, sleep/wake and connections across networks also remain unverified. Details (Traditional Chinese): [structure review](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/STRUCTURE-REVIEW-2026-12-25.md), [bitrate control](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/STREAM-RATE-LIMIT.md), [file transfer speed](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md) and [remote audio](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/REMOTE-AUDIO.md). The phone clipboard supports plain text only (32 KiB). Remote audio, pre-login services and WinPE remain experimental.

## 日本語

- 接続と画面表示が速くなりました。最初の画面が早く表示され、十分に速いネットワークでは、ウィンドウの切り替えやスクロールなど画面全体の更新も早く届きます。
- 通信量を削減しました。リモート画面が静止している間の送信量が大幅に減ります。Mac で接続ウィンドウを最小化したり完全に隠したりした場合も、フレーム数と通信量を自動的に下げます。
- ファイル転送が速く、確実になりました。ダウンロードと遅延の大きいネットワークでの転送が明らかに速くなり、リモート側が忙しいときやネットワークが短時間止まった後も自動的に再開します。送信前に空き容量も確認します。
- 再接続が速くなりました。ネットワークの切断、別の Wi-Fi への切り替え、スリープの後に、以前の接続に長く妨げられなくなりました。リモートが別のデバイスから接続中の場合や、Mac で「アクセシビリティ」が許可されていない場合は、理由をすぐに表示します。
- スクリーンショットやコピーの直後に貼り付けると古い内容が貼り付けられる問題と、大きな内容の送信中に貼り付けが反応しない問題を修正しました。
- リモート音声がしばらく再生した後に途切れたり無音になったりする問題を修正しました。ヘッドホンを外したときやオーディオデバイスを切り替えたときも自動的に復旧します。
- コマンドラインとファイル転送のウィンドウが速く開き、メモリ使用量も減りました。大量の出力中でも Ctrl+C を押すとすぐに止まります。
- 画面や表示範囲を切り替えた後に古い画面のままになる問題を修正しました。接続先の Mac でディスプレイを増減しても、見ていた画面を引き続き表示します。
- リモートデスクトップの接続中やファイル転送中に、Mac と Windows が操作がないことを理由にスリープしなくなりました。
- コンピューターの時刻やタイムゾーンが間違っていても接続できるようになりました。
- 接続パスワードをランダムに生成できるようになり、簡単すぎる場合は注意を表示します。IP 直接接続を許可している場合の、パスワードの繰り返しの推測に対する保護も強化しました。
- アプリの更新：「後で」を選んだ後に自動でインストールされなくなりました。中断したダウンロードは続きから再開し、確認に失敗した場合は約 5 分後に再試行します。いずれも、このバージョンをインストールした後の次回の更新から有効です。
- 英語以外の Windows で AI（MCP）がコマンドを実行したときの文字化けを修正しました。

両側を更新してから再接続してください。どちらか一方が前のバージョンでも接続できます。画面の速さ、通信量、ダウンロード速度の改善は主に接続先、音声とファイルウィンドウの改善は主に操作側の更新で有効になります。古い内容が貼り付けられる問題の修正、再接続の高速化、接続できない理由の表示、遅延の大きいネットワークでの転送速度、ウィンドウを隠したときの通信量の削減には、両側の更新が必要です。

動作の変更が 2 つあります。ビットレートの上限は長時間の平均として扱うようになり、画面がしばらく静止した後の 1 秒間は最大で上限の 2 倍まで送信することがあります。また、リモートデスクトップの接続中、macOS の接続先は操作がなくてもディスプレイを消さないため、無操作による自動ロックは接続が終わるまで延期されます。

配布物は署名・公証・チケット添付済みの macOS Apple Silicon DMG とアプリ、Windows x64／ARM64 Portable・サービス ZIP、Linux x64／arm64 CLI Host ZIP、実験版 WinPE x64 ZIP です。macOS では画面収録とアクセシビリティを許可してください。Linux はコマンドライン Host のみです。コンテナーなどハードウェア識別子を読み取れない環境でも、`-room` でデバイス ID を指定すると IP 直接接続を利用できます。

Windows の `-portable.zip` を書き込み可能なフォルダーに全て展開し、DLL とライセンスを保持して `YourDesk.exe` を実行してください。WebView2 Runtime が必要です。NSIS インストーラーは提供せず、ZIP 内 EXE は信頼されたコード署名が未対応のため警告が出る場合があります。`-service.zip` は承認済みサービスの更新専用です。オンライン OTA はサービスの引き継ぎを維持します。初回導入・旧サービス移行には管理者の許可が必要で、ローカルパッケージから保護サービスを更新する際にも今回の UAC 承認が必要です。システム操作を許可すると実行中サービスが安全なデスクトップを扱え、ログイン前起動の有効化は必須ではありません。権限のない Host は対応できず、全ドライバーでの UAC 操作を実機確認済みとはしていません。旧版を手動置換する前はサービスを削除して APP を終了してください。ログイン前起動の無効化や ZIP 置換だけでは既存サービスの削除・更新は行われません。

Android は従来の [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip) をご利用ください。 Android 8.0 以降の arm64 スマートフォン向け Viewer です。ZIP を展開し、正式署名 APK をインストールしてください。同じ署名と applicationId を使用するため、アンインストールせず更新できます。`1.26.1003 build 2028` より前の版は一度手動更新が必要です。更新機能のある版はホーム画面が前面で待機中に検出・ダウンロードし、接続やバックグラウンド移行時に停止します。インストールにはユーザーと Android の確認が必要で、要求された場合は YourDesk からのインストールを許可してください。スマートフォンの被制御、専用ファイル転送、AV1 は Android 版の対象外です。

以下はすべて macOS でのローカルまたはシミュレーションの結果で、ハードウェア、ネットワーク、画面の内容によって変わります。静止した 1080p のテスト画面で、通信量は 5.0 から 0.4 Mbps に減りました。ローカル接続での最初の画面は 0.87 秒から 0.36 秒に、100 Mbps・往復遅延 10 ms のシミュレーションでは 600 KB の画面が 0.42 秒から 0.07 秒に短縮しました。約 12 Mbps 以下では明らかな差はありません。速度を超えたパケットを破棄するネットワークでは、まれに 1 枚の画面が遅れることがあり、シミュレーションでは最長約 2.7 秒でした。通信量の削減は Windows のハードウェアエンコードにはまだ適用されません。Windows 版はビルドとパッケージ化のみを確認し、実機ではテストしていません。実際の Wi-Fi の切り替え、ケーブルの抜き差し、スリープ復帰、異なるネットワーク間での検証も未実施です。詳細（繁体字中国語）：[全体構造の見直し](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/STRUCTURE-REVIEW-2026-12-25.md)、[ビットレートの制御](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/STREAM-RATE-LIMIT.md)、[ファイル転送の速度](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md)、[リモート音声](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/REMOTE-AUDIO.md)。スマートフォンのクリップボードはプレーンテキスト（32 KiB）のみです。リモート音声、ログイン前サービス、WinPE は実験段階です。

## 한국어

- 연결과 화면 표시가 빨라졌습니다. 첫 화면이 더 일찍 나타나고, 충분히 빠른 네트워크에서는 창 전환이나 스크롤처럼 화면 전체가 바뀌는 내용도 더 빨리 도착합니다.
- 데이터 사용량이 줄었습니다. 원격 화면이 멈춰 있을 때 전송량이 크게 줄며, Mac에서 연결 창을 최소화하거나 완전히 가리면 프레임 수와 데이터 사용량도 자동으로 낮춥니다.
- 파일 전송이 더 빠르고 안정적입니다. 다운로드와 지연이 큰 네트워크에서의 전송이 눈에 띄게 빨라졌고, 원격 컴퓨터가 바쁘거나 네트워크가 잠시 멈춘 뒤에도 자동으로 이어집니다. 보내기 전에 남은 공간도 확인합니다.
- 재연결이 빨라졌습니다. 네트워크가 끊기거나 다른 Wi-Fi로 옮기거나 절전 모드에서 돌아온 뒤, 이전 연결 때문에 오래 막히지 않습니다. 원격 컴퓨터에 다른 기기가 연결되어 있거나 Mac에서 ‘손쉬운 사용’을 허용하지 않은 경우 그 이유를 바로 알려 줍니다.
- 스크린샷이나 복사 직후 붙여넣으면 이전 내용이 붙던 문제와, 큰 내용을 보내는 동안 붙여넣기가 반응하지 않던 문제를 수정했습니다.
- 원격 오디오를 한동안 재생하면 끊기거나 소리가 나지 않던 문제를 수정했습니다. 헤드폰을 빼거나 오디오 장치를 바꾼 뒤에도 자동으로 복구됩니다.
- 명령줄 창과 파일 전송 창이 더 빨리 열리고 메모리를 덜 사용합니다. 출력이 많을 때도 Ctrl+C를 누르면 곧 멈춥니다.
- 화면이나 보기 영역을 전환한 뒤 이전 화면에 머물던 문제를 수정했습니다. 호스트 Mac에서 디스플레이를 추가하거나 제거해도 보고 있던 화면을 계속 표시합니다.
- 원격 데스크톱 연결이나 파일 전송 중에는 Mac과 Windows가 사용하지 않는다는 이유로 절전 모드로 들어가지 않습니다.
- 컴퓨터의 시간이나 시간대가 잘못 설정되어 있어도 연결할 수 있습니다.
- 연결 비밀번호를 무작위로 생성할 수 있고, 너무 단순하면 알려 줍니다. IP 직접 연결을 허용한 경우 비밀번호를 반복해서 추측하는 시도도 더 잘 막습니다.
- 앱 업데이트: ‘나중에’를 선택한 뒤 자동으로 설치되지 않습니다. 중단된 다운로드는 이어서 진행하고, 확인에 실패하면 약 5분 뒤 다시 시도합니다. 이 버전을 설치한 다음 번 업데이트부터 적용됩니다.
- 영어가 아닌 Windows에서 AI(MCP)가 명령을 실행할 때 출력이 깨지던 문제를 수정했습니다.

양쪽을 모두 업데이트한 다음 다시 연결하세요. 한쪽이 이전 버전이어도 연결할 수 있습니다. 화면 속도, 데이터 사용량, 다운로드 속도는 주로 호스트를, 오디오와 파일 창은 주로 조작하는 쪽을 업데이트하면 개선됩니다. 이전 내용이 붙던 문제의 수정, 빠른 재연결, 연결할 수 없는 이유 표시, 지연이 큰 네트워크에서의 전송 속도, 창을 가렸을 때의 데이터 절감은 양쪽 모두 업데이트해야 합니다.

두 가지 동작이 바뀌었습니다. 비트레이트 제한은 이제 장시간 평균으로 계산하므로, 화면이 한동안 멈춰 있다가 바뀌면 처음 1초 동안 제한의 최대 두 배까지 전송할 수 있습니다. 또한 원격 데스크톱 연결 중에는 macOS 호스트가 사용하지 않아도 디스플레이를 끄지 않으므로, 미사용으로 인한 자동 잠금이 연결이 끝날 때까지 미뤄집니다.

서명 및 공증을 마치고 티켓을 첨부한 macOS Apple Silicon DMG와 앱, Windows x64/ARM64 Portable 및 서비스 ZIP, Linux x64/arm64 CLI Host ZIP, 실험용 WinPE x64 ZIP을 제공합니다. macOS에서는 화면 기록과 손쉬운 사용을 허용하세요. Linux는 명령줄 Host만 지원합니다. 컨테이너처럼 하드웨어 식별자를 읽을 수 없는 환경에서도 `-room`으로 장치 ID를 지정하면 IP 직접 연결을 사용할 수 있습니다.

Windows에서는 `-portable.zip` 전체를 쓰기 가능한 폴더에 풀고 DLL·라이선스를 유지한 채 `YourDesk.exe`를 실행하세요. WebView2 Runtime이 필요합니다. NSIS 설치 EXE 없이 ZIP만 제공하며, 내부 EXE에는 신뢰할 수 있는 코드 서명이 없어 시스템 경고가 표시될 수 있습니다. `-service.zip`은 승인된 서비스 업데이트 전용입니다. 온라인 OTA는 서비스 인계를 유지합니다. 최초 설치나 구형 서비스 이전에는 관리자 승인이 필요하고, 로컬 패키지로 보호된 서비스를 업데이트할 때도 해당 업데이트의 UAC 승인이 필요합니다. 시스템 제어를 승인하면 로그인 전 시작을 켜지 않아도 실행 중 서비스가 보안 데스크톱을 처리할 수 있습니다. 권한 없는 Host는 처리할 수 없으며, 모든 드라이버의 UAC 동작을 실기기 검증한 것은 아닙니다. 이전 설치를 수동 교체할 때는 시스템 서비스를 제거한 뒤 앱을 종료하세요. 로그인 전 시작을 끄거나 ZIP만 교체해도 기존 서비스 사본은 제거·업데이트되지 않습니다.

Android는 기존 [1.26.1110 build 1451 (ZIP)](https://github.com/VaderChen/YourDesk/releases/download/1.26.1110-build-1451/YourDesk-1.26.1110-build-1451-android-arm64.zip)을 사용하세요. Android 8.0 이상 arm64 휴대폰용 Viewer입니다. ZIP을 풀고 정식 서명 APK를 설치하세요. 기존 서명과 applicationId를 유지하므로 앱 삭제 없이 업데이트할 수 있습니다. `1.26.1003 build 2028` 이전 버전은 한 번 수동 업데이트해야 합니다. 업데이트 기능이 있는 버전은 홈 화면이 전경에서 대기 중일 때 감지·다운로드하며 연결하거나 백그라운드로 이동하면 중단합니다. 설치는 사용자와 Android 확인이 필요하며, 요청 시 YourDesk를 설치 출처로 허용하세요. 휴대폰 원격 제어, 전용 파일 전송과 AV1은 Android 버전에 포함되지 않습니다.

아래 수치는 모두 macOS에서 로컬 또는 시뮬레이션으로 측정한 결과이며 하드웨어, 네트워크, 화면 내용에 따라 달라집니다. 정지된 1080p 테스트 화면에서 데이터 사용량은 5.0에서 0.4 Mbps로 줄었습니다. 로컬 연결의 첫 화면은 0.87초에서 0.36초로, 100 Mbps·왕복 지연 10 ms 시뮬레이션에서 600 KB 화면은 0.42초에서 0.07초로 줄었습니다. 약 12 Mbps 이하에서는 뚜렷한 차이가 없습니다. 속도를 넘는 패킷을 바로 버리는 네트워크에서는 가끔 화면 한 장이 늦어질 수 있으며, 시뮬레이션에서는 최대 약 2.7초였습니다. 데이터 절감은 아직 Windows 하드웨어 인코딩에 적용되지 않습니다. Windows 버전은 빌드와 패키징만 확인했으며 실기기에서 테스트하지 않았습니다. 실제 Wi-Fi 전환, 네트워크 케이블 분리, 절전 복귀, 서로 다른 네트워크 간 연결도 아직 검증하지 않았습니다. 자세한 내용(번체 중국어): [전체 구조 검토](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/STRUCTURE-REVIEW-2026-12-25.md), [비트레이트 제어](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/STREAM-RATE-LIMIT.md), [파일 전송 속도](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/FILE-TRANSFER-THROUGHPUT-2026-12-25.md), [원격 오디오](https://github.com/VaderChen/YourDesk/blob/1.26.1227-build-1720/docs/REMOTE-AUDIO.md). 휴대폰 클립보드는 일반 텍스트(32 KiB)만 지원합니다. 원격 오디오, 로그인 전 서비스와 WinPE는 실험 단계입니다.
