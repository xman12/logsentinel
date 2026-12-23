import AppKit
import WebKit
import ServiceManagement
import UserNotifications

struct Incident: Decodable {
    let ID, Project, Severity: String
}
struct Snapshot: Decodable {
    let Active, Failed, Actions, Critical, High: Int
    let Recent: [Incident]
}
struct Ready: Decodable { let host, token: String }

final class App: NSObject, NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate, UNUserNotificationCenterDelegate {
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1220, height: 800),
                          styleMask: [.titled,.closable,.miniaturizable,.resizable], backing: .buffered, defer: false)
    let tray = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    let prefs = UserDefaults.standard
    let files = FileManager.default
    let support = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/LogSentinel")
    var child: Process?
    var input: FileHandle?
    var view: WKWebView?
    var base: URL?
    var pending: String?
    var loaded = false
    var quitting = false
    var attempts = 0
    var snapshot: Snapshot?
    var paused: Bool { prefs.bool(forKey:"paused") }

    func applicationDidFinishLaunching(_ notification: Notification) {
        signal(SIGPIPE, SIG_IGN)
        window.title = "LogSentinel"
        window.minSize = NSSize(width: 840,height: 540)
        window.isReleasedWhenClosed = false
        window.delegate = self
        window.center()
        window.setFrameAutosaveName("Main")
        let main = NSMenu()
        let app = NSMenu(title:"LogSentinel")
        main.addItem(withTitle:"LogSentinel",action:nil,keyEquivalent:"").submenu = app
        item(app,"Открыть LogSentinel",#selector(show),"o")
        item(app,"Скрыть",#selector(NSApplication.hide(_:)),"h")
        item(app,"Завершить LogSentinel",#selector(NSApplication.terminate(_:)),"q")
        let edit = NSMenu(title:"Правка")
        main.addItem(withTitle:"Правка",action:nil,keyEquivalent:"").submenu = edit
        for (name,cmd,key) in [("Отменить","undo:","z"),("Повторить","redo:","Z"),("Вырезать","cut:","x"),("Копировать","copy:","c"),("Вставить","paste:","v"),("Выбрать всё","selectAll:","a")] {
            edit.addItem(withTitle:name,action:Selector(cmd),keyEquivalent:key)
        }
        let win = NSMenu(title:"Окно")
        main.addItem(withTitle:"Окно",action:nil,keyEquivalent:"").submenu = win
        win.addItem(withTitle:"Закрыть",action:#selector(NSWindow.performClose(_:)),keyEquivalent:"w")
        win.addItem(withTitle:"Свернуть",action:#selector(NSWindow.performMiniaturize(_:)),keyEquivalent:"m")
        NSApp.mainMenu = main
        UNUserNotificationCenter.current().delegate = self
        NSWorkspace.shared.notificationCenter.addObserver(self,selector:#selector(wake),name:NSWorkspace.didWakeNotification,object:nil)
        if !prefs.bool(forKey:"hiddenStart") { show() }
        launch()
    }

    @objc func show() {
        window.deminiaturize(nil)
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps:true)
    }
    func windowShouldClose(_ sender:NSWindow) -> Bool { sender.orderOut(nil); return false }
    func applicationShouldHandleReopen(_ sender:NSApplication,hasVisibleWindows flag:Bool)->Bool { show(); return true }
    func applicationShouldTerminate(_ sender:NSApplication)->NSApplication.TerminateReply {
        quitting = true
        guard let p = child, p.isRunning else { return .terminateNow }
        try? input?.close()
        p.terminate()
        DispatchQueue.main.asyncAfter(deadline:.now()+12) {
            if p.isRunning { kill(p.processIdentifier,SIGKILL) }
        }
        return .terminateLater
    }

    func launch() {
        guard !quitting,child == nil else { return }
        snapshot = nil
        refresh()
        let p = Process(), reader = Pipe(), writer = Pipe()
        p.executableURL = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/logsentinel")
        var env = ProcessInfo.processInfo.environment
        let home = files.homeDirectoryForCurrentUser.path
        env["PATH"] = "\(home)/.local/bin:/opt/homebrew/bin:/usr/local/bin:" + (env["PATH"] ?? "/usr/bin:/bin")
        env["LOGSENTINEL_DATA_DIR"] = support.path
        for key in ["DB_PATH","REPOS_DIR","CODEX_HOME","CURSOR_HOME","ENCRYPTION_KEY"] {
            env.removeValue(forKey:"LOGSENTINEL_"+key)
        }
        p.arguments = ["--desktop"]
        env["LOGSENTINEL_SESSION_KEY_PIPE"] = "1"
        p.environment = env
        p.standardOutput = reader
        p.standardInput = writer
        p.terminationHandler = { process in
            DispatchQueue.main.async {
                guard self.child === process else {return}
                self.child = nil
                self.input = nil
                if self.quitting { NSApp.reply(toApplicationShouldTerminate:true);return }
                self.loaded = false
                self.view?.removeFromSuperview()
                self.view = nil
                self.snapshot = nil
                self.attempts += 1
                self.refresh()
                if self.attempts <= 3 {
                    DispatchQueue.main.asyncAfter(deadline:.now()+2) { self.launch() }
                } else { self.message("Сервер остановлен. Повторите запуск из меню LogSentinel.") }
            }
        }
        do {
            try files.createDirectory(at:support,withIntermediateDirectories:true,attributes:[.posixPermissions:0o700])
            p.currentDirectoryURL = support
            let key = try DesktopKey.load(directory:support)
            try p.run()
            try writer.fileHandleForWriting.write(contentsOf:Data((Data(key.utf8).base64EncodedString()+"\n").utf8))
        } catch { if p.isRunning {p.terminate()}; message(error.localizedDescription);return }
        child = p
        input = writer.fileHandleForWriting
        if paused { send("pause") }
        DispatchQueue.global(qos:.utility).async {
            var buffer = Data()
            while true {
                let chunk = reader.fileHandleForReading.availableData
                if chunk.isEmpty { break }
                buffer.append(chunk)
                while let end = buffer.firstIndex(of:10) {
                    let line = Data(buffer[..<end])
                    buffer.removeSubrange(...end)
                    DispatchQueue.main.async {
                        if self.child === p && !self.quitting {self.receive(line)}
                    }
                }
            }
        }
    }

    func receive(_ line:Data) {
        let decoder = JSONDecoder()
        if let ready = try? decoder.decode(Ready.self,from:line) {
            guard let url = URL(string:"http://"+ready.host+"/"),url.host=="127.0.0.1" else {return}
            base = url
            let config = WKWebViewConfiguration()
            config.websiteDataStore = .nonPersistent()
            let web = WKWebView(frame:.zero,configuration:config)
            web.navigationDelegate = self
            web.uiDelegate = self
            window.contentView = web
            view = web
            let cookie = HTTPCookie(properties:[.name:"ls_session",.value:ready.token,.domain:"127.0.0.1",.path:"/",HTTPCookiePropertyKey("HttpOnly"):"TRUE",HTTPCookiePropertyKey("SameSite"):"Strict"])!
            config.websiteDataStore.httpCookieStore.setCookie(cookie) {
                web.load(URLRequest(url:url))
            }
        } else if let state = try? decoder.decode(Snapshot.self,from:line) {
            snapshot = state
            refresh()
        } else if let incident = try? decoder.decode(Incident.self,from:line), prefs.bool(forKey:"notify") {
            let content = UNMutableNotificationContent()
            content.title = "LogSentinel · "+incident.Severity
            content.body = incident.Project+" требует внимания"
            UNUserNotificationCenter.current().add(UNNotificationRequest(identifier:incident.ID,content:content,trigger:nil))
        }
    }

    func send(_ command:String) { try? input?.write(contentsOf:Data((command+"\n").utf8)) }
    @objc func wake() { send("wake") }
    @objc func scan() { send("scan") }
    @objc func toggle() {
        prefs.set(!paused,forKey:"paused")
        send(paused ? "pause":"resume")
        if !paused {wake()}
        refresh()
    }
    @objc func retry() { attempts=0;launch() }
    @objc func folder() { NSWorkspace.shared.open(support) }
    @objc func hiddenStart() { prefs.set(!prefs.bool(forKey:"hiddenStart"),forKey:"hiddenStart");refresh() }
    @objc func login() {
        do {
            if SMAppService.mainApp.status == .enabled {try SMAppService.mainApp.unregister()}
            else {try SMAppService.mainApp.register()}
            if SMAppService.mainApp.status == .requiresApproval { SMAppService.openSystemSettingsLoginItems() }
        } catch {message(error.localizedDescription)}
        refresh()
    }
    @objc func notifications() {
        if prefs.bool(forKey:"notify") { prefs.set(false,forKey:"notify");refresh();return }
        UNUserNotificationCenter.current().requestAuthorization(options:[.alert]) { allowed,_ in
            DispatchQueue.main.async {
                self.prefs.set(allowed,forKey:"notify")
                if !allowed {self.message("Разрешите уведомления в системных настройках macOS.")}
                self.refresh()
            }
        }
    }
    func userNotificationCenter(_ center:UNUserNotificationCenter,didReceive response:UNNotificationResponse,withCompletionHandler completionHandler:@escaping ()->Void) {
        DispatchQueue.main.async {self.open(response.notification.request.identifier);completionHandler()}
    }

    @discardableResult func item(_ menu:NSMenu,_ title:String,_ action:Selector? = nil,_ key:String = "") -> NSMenuItem {
        let entry = menu.addItem(withTitle:title,action:action,keyEquivalent:key)
        if action != nil && action != #selector(NSApplication.hide(_:)) && action != #selector(NSApplication.terminate(_:)) {entry.target = self}
        return entry
    }
    func refresh() {
        let menu = NSMenu()
        let count = snapshot?.Actions ?? 0
        let failed = (snapshot?.Failed ?? 0)>0
        let icon = snapshot == nil ? "ellipsis.circle" : paused ? "pause.circle" : failed || count>0 ? "exclamationmark.triangle" : "waveform.path.ecg"
        tray.button?.image = NSImage(systemSymbolName:icon,accessibilityDescription:"LogSentinel")
        tray.button?.title = count>0 ? " \(count)" : ""
        NSApp.dockTile.badgeLabel = count>0 ? String(count):nil
        item(menu,"Открыть LogSentinel",#selector(show))
        if let s = snapshot {
            item(menu,paused ? "Опрос приостановлен" : "Активных проектов · \(s.Active)")
            if failed { item(menu,"Ошибок опроса · \(s.Failed)") }
            item(menu,"Критические · \(s.Critical)    Высокие · \(s.High)")
            for inc in s.Recent {
                item(menu,"\(inc.Project) · \(inc.Severity)",#selector(selectIncident(_:))).representedObject = inc.ID
            }
            menu.addItem(.separator())
            if !paused { item(menu,"Проверить активные проекты",#selector(scan)) }
            item(menu,paused ? "Возобновить опрос":"Приостановить опрос",#selector(toggle))
        } else if child == nil {item(menu,"Запустить сервер",#selector(retry))}
        menu.addItem(.separator())
        item(menu,"Уведомления High и Critical",#selector(notifications)).state = prefs.bool(forKey:"notify") ? .on:.off
        item(menu,"Запускать при входе",#selector(login)).state = SMAppService.mainApp.status == .enabled ? .on:.off
        item(menu,"Запускать без окна",#selector(hiddenStart)).state = prefs.bool(forKey:"hiddenStart") ? .on:.off
        item(menu,"Открыть папку данных",#selector(folder))
        menu.addItem(.separator())
        item(menu,"Завершить LogSentinel",#selector(NSApplication.terminate(_:)),"q").target = NSApp
        tray.menu = menu
    }

    @objc func selectIncident(_ sender:NSMenuItem) {if let id=sender.representedObject as? String {open(id)}}
    func open(_ id:String) {show();pending=id;deliver()}
    func deliver() {
        guard loaded,let id=pending else{return}
        pending=nil
        view?.callAsyncJavaScript("window.dispatchEvent(new CustomEvent('desktopIncident',{detail:id}))",arguments:["id":id],in:nil,in:.page,completionHandler:nil)
    }
    func webView(_ webView:WKWebView,didFinish navigation:WKNavigation!) {loaded=true;deliver()}
    func webViewWebContentProcessDidTerminate(_ webView:WKWebView) {loaded=false;webView.reload()}
    func webView(_ webView:WKWebView,decidePolicyFor action:WKNavigationAction,decisionHandler:@escaping(WKNavigationActionPolicy)->Void) {
        guard let url=action.request.url,let base=base else {decisionHandler(.cancel);return}
        if url.scheme==base.scheme && url.host==base.host && url.port==base.port {decisionHandler(.allow);return}
        if action.navigationType == .linkActivated && ["https","http"].contains(url.scheme ?? "") {NSWorkspace.shared.open(url)}
        decisionHandler(.cancel)
    }
    func message(_ text:String) {let alert=NSAlert();alert.messageText=text;alert.runModal()}
    func webView(_ webView:WKWebView,runJavaScriptAlertPanelWithMessage text:String,initiatedByFrame frame:WKFrameInfo,completionHandler:@escaping()->Void) {
        message(text);completionHandler()
    }
    func webView(_ webView:WKWebView,runJavaScriptConfirmPanelWithMessage text:String,initiatedByFrame frame:WKFrameInfo,completionHandler:@escaping(Bool)->Void) {
        let alert=NSAlert()
        alert.messageText=text
        alert.addButton(withTitle:"Продолжить")
        alert.addButton(withTitle:"Отмена")
        completionHandler(alert.runModal() == .alertFirstButtonReturn)
    }
}

let application=NSApplication.shared
let delegate=App()
application.delegate=delegate
application.setActivationPolicy(.regular)
application.run()
