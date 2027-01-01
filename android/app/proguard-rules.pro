# 只移除第三方函式庫中沒有使用的程式碼（大多來自相機與條碼掃描），減少 App 的大小與載入的記憶體。
# 不改名：當機紀錄可以直接閱讀，也不需要隨每個版本保存對照表。
-dontobfuscate

# App 自己的類別全部保留：網頁、Go 核心與測試都會以名稱存取，能省下的也很少。
-keep class com.yourdesk.** { *; }

# 網頁只能呼叫帶有 @JavascriptInterface 的方法，標註必須保留。
-keepattributes RuntimeVisibleAnnotations,RuntimeVisibleParameterAnnotations,AnnotationDefault
