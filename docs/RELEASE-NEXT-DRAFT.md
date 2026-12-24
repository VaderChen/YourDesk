# 待發行修正

靜止畫面的 3 FPS 更新下限與 macOS Dock 單一圖示已整理至 [1.26.1218 build 2324](RELEASE-1.26.1218-build-2324.md)。仍待 Windows 實機及跨網路長時間驗證。

- 提升連線穩定度：待機 Host 主動察覺失效的訊號連線與網路變更並重新註冊、維持待機期間的 NAT 映射；自動重連可等待網路恢復；HTTPS 備援容忍短暫中斷（含 Android）。範圍與限制見[遠端重連](REMOTE-RECONNECT.md)。待實機驗證切換 Wi-Fi 與休眠喚醒。
