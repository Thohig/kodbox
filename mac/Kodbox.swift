// Kodbox för macOS: en ikon som visar filarkivet som en disk i Finder.
//
// Appen startar rclone, som monterar arkivet i ~/Kodbox med sftp och din
// vanliga SSH-nyckel. Arkivet är monterat så länge appen är igång. När
// den avslutas väntar den tills allt som är sparat är skickat.
//
// rclone tar emot filen innan Kodbox har sagt ja. Därför läser appen
// rclones kö och säger till när Kodbox nekar en fil.
//
// Inställningarna skrivs av installera.sh.
import AppKit

let env = ProcessInfo.processInfo.environment
let home = NSHomeDirectory()
let support = env["KODBOX_APP_DIR"] ?? home + "/Library/Application Support/Kodbox"
let mountPoint = env["KODBOX_MOUNT"] ?? home + "/Kodbox"
let config = support + "/rclone.conf"
let socketPath = support + "/rc.sock"
let logPath = support + "/rclone.log"
let cache = support + "/cache"
let rescue = env["KODBOX_RESCUE"] ?? home + "/Kodbox – inte sparat"
let files = FileManager.default

@discardableResult
func run(_ tool: String, _ args: [String]) -> (status: Int32, out: Data) {
    let p = Process(), pipe = Pipe()
    p.executableURL = URL(fileURLWithPath: tool)
    p.arguments = args
    p.standardOutput = pipe
    p.standardError = FileHandle.nullDevice
    do { try p.run() } catch { return (-1, Data()) }
    let out = pipe.fileHandleForReading.readDataToEndOfFile()
    p.waitUntilExit()
    return (p.terminationStatus, out)
}

/// isMounted frågar systemets lista utan att röra disken, som kan ha hängt sig.
func isMounted() -> Bool {
    let path = (try? files.destinationOfSymbolicLink(atPath: mountPoint)) ?? URL(fileURLWithPath: mountPoint).path
    var list: UnsafeMutablePointer<statfs>?
    let n = getmntinfo(&list, MNT_NOWAIT)
    return (0..<Int(n)).contains { i in
        withUnsafePointer(to: &list![i].f_mntonname) {
            $0.withMemoryRebound(to: CChar.self, capacity: Int(MAXPATHLEN)) { String(cString: $0) == path }
        }
    }
}

struct Waiting: Decodable {
    let name: String
    let tries: Int
    /// Finders egna filer. Kodbox tar inte emot dem, och ingen saknar dem.
    var hidden: Bool { (name as NSString).lastPathComponent.hasPrefix(".") }
}

/// queue är filerna som inte är skickade än. nil: rclone svarar inte.
func queue() -> [Waiting]? {
    struct Answer: Decodable { let queue: [Waiting]? }
    let r = run("/usr/bin/curl", ["-s", "-f", "-m", "5", "-X", "POST", "--unix-socket", socketPath, "http://localhost/vfs/queue"])
    guard r.status == 0, let a = try? JSONDecoder().decode(Answer.self, from: r.out) else { return nil }
    return (a.queue ?? []).filter { !$0.hidden }
}

/// refusal är varför Kodbox nekade filen, eller nil om den inte är nekad
/// (till exempel för att nätet är borta, då rclone försöker igen).
func refusal(_ w: Waiting) -> String? {
    guard w.tries > 0, let log = try? String(contentsOfFile: logPath, encoding: .utf8),
          let line = log.split(separator: "\n").last(where: { $0.contains(" : \(w.name): vfs cache: failed to upload") }) else { return nil }
    if line.contains("det finns redan en fil") { return "filen är någon annans, och bara den får ändra den" }
    if let r = line.range(of: "Kodbox: ") { return String(line[r.upperBound...].prefix { $0 != "\"" }) }
    if line.contains("permission denied") { return "du har inte rätt att lägga filer där" }
    if line.contains("file does not exist") { return "filer måste ligga i en area, inte utanför" }
    return nil
}

final class App: NSObject, NSApplicationDelegate {
    var rclone: Process?
    var told = Set<String>()
    var timer: Timer?
    var busy = true       // monterar eller kopplar från
    var checking = false
    let work = DispatchQueue(label: "kodbox")

    func applicationDidFinishLaunching(_ n: Notification) {
        work.async {
            let problem = self.mount()
            DispatchQueue.main.async {
                self.busy = false
                if let problem {
                    self.say("Arkivet gick inte att montera", problem)
                    exit(1)
                }
                self.openFolder()
                self.timer = Timer.scheduledTimer(withTimeInterval: 4, repeats: true) { _ in self.check() }
            }
        }
    }

    // Ikonen klickas när appen redan är igång.
    func applicationShouldHandleReopen(_ a: NSApplication, hasVisibleWindows: Bool) -> Bool {
        if busy { return false }
        switch ask("Filarkivet är monterat", "Du hittar det i mappen Kodbox.", ["Öppna mappen", "Koppla från", "Avbryt"]) {
        case 0: openFolder()
        case 1: NSApp.terminate(nil)
        default: break
        }
        return false
    }

    func applicationShouldTerminate(_ a: NSApplication) -> NSApplication.TerminateReply {
        if busy { return .terminateCancel }
        busy = true
        NSApp.dockTile.badgeLabel = "…"
        work.async {
            let done = self.unmount()
            DispatchQueue.main.async {
                NSApp.dockTile.badgeLabel = nil
                self.busy = false
                NSApp.reply(toApplicationShouldTerminate: done)
            }
        }
        return .terminateLater
    }

    /// mount monterar arkivet och ger felet som text om det inte gick.
    func mount() -> String? {
        if isMounted() {
            if queue() != nil { return nil } // rclone lever kvar sedan förut
            run("/sbin/umount", ["-f", mountPoint])
        }
        guard files.fileExists(atPath: config) else { return "Inställningarna saknas. Kör installera.sh igen." }
        guard let tool = ["/opt/homebrew/bin/rclone", "/usr/local/bin/rclone"].first(where: files.isExecutableFile) else {
            return "rclone finns inte. Kör installera.sh igen."
        }
        try? files.createDirectory(atPath: mountPoint, withIntermediateDirectories: true)
        let inside = ((try? files.contentsOfDirectory(atPath: mountPoint)) ?? []).filter { $0 != ".DS_Store" }
        if !inside.isEmpty { return "Mappen \(mountPoint) har filer i sig. Flytta dem först, annars skulle de döljas av arkivet." }
        try? files.removeItem(atPath: socketPath)
        try? files.removeItem(atPath: logPath)

        let p = Process()
        p.executableURL = URL(fileURLWithPath: tool)
        p.arguments = ["nfsmount", "kodbox:", mountPoint, "--config", config,
                       "--vfs-cache-mode", "full", "--vfs-write-back", "2s", "--cache-dir", cache, "--dir-cache-time", "10s",
                       "--contimeout", "15s", "--retries", "1", "--low-level-retries", "2",
                       "--rc", "--rc-no-auth", "--rc-addr", "unix://" + socketPath,
                       "--log-file", logPath, "--log-level", "NOTICE"]
        p.standardInput = FileHandle.nullDevice
        p.standardOutput = FileHandle.nullDevice
        p.standardError = FileHandle.nullDevice
        do { try p.run() } catch { return error.localizedDescription }
        rclone = p
        for _ in 0..<120 {
            if isMounted(), queue() != nil { return nil }
            if !p.isRunning { break }
            usleep(250_000)
        }
        if p.isRunning { p.terminate() }
        return why()
    }

    /// why gör rclones sista fel till något man kan göra något åt.
    func why() -> String {
        let log = (try? String(contentsOfFile: logPath, encoding: .utf8)) ?? ""
        let last = log.split(separator: "\n").last { $0.contains("CRITICAL") || $0.contains("ERROR") }.map(String.init) ?? ""
        let hints = [ // från rclone
            ("knownhosts", "Serverns nyckel är inte den som din dator känner igen. Ring upp Kodbox i terminalen och kör sedan installera.sh igen."),
            ("unable to authenticate", "Kodbox kände inte igen din nyckel. Har den en lösenfras måste den läggas i ssh-agent först: ssh-add"),
            ("couldn't connect", "Kodbox svarar inte. Kontrollera att du har nät."),
            ("connection refused", "Kodbox svarar inte."),
            ("timeout", "Kodbox svarar inte. Kontrollera att du har nät."),
            ("couldn't initialise SFTP", "Kodbox släppte inte in dig i filarkivet. Antingen hör nyckeln inte till något konto, eller så är arkivet redan öppet på andra datorer. Högst två anslutningar åt gången."),
        ]
        for (word, text) in hints where last.localizedCaseInsensitiveContains(word) { return text }
        return last.isEmpty ? "rclone svarade inte." : last
    }

    /// check säger till när Kodbox har nekat en fil, eller när disken är borta.
    func check() {
        if busy || checking { return }
        checking = true
        work.async {
            // Dör rclone låter macOS disken stå kvar, men den svarar inte.
            let gone = !isMounted() || (self.rclone.map { !$0.isRunning } ?? (queue() == nil))
            let refused = (gone ? nil : queue())?.compactMap { w in refusal(w).map { (w.name, $0) } } ?? []
            DispatchQueue.main.async {
                defer { self.checking = false }
                if self.busy { return }
                if gone {
                    self.busy = true
                    self.rclone?.terminate()
                    if isMounted() { run("/sbin/umount", ["-f", mountPoint]) }
                    self.say("Filarkivet är frånkopplat", "Klicka på ikonen igen för att montera det. Det som inte hann skickas ligger kvar och skickas då.")
                    exit(0)
                }
                self.told.formIntersection(refused.map(\.0)) // den som gick fram till slut får sägas igen
                let new = refused.filter { !self.told.contains($0.0) }
                self.told.formUnion(new.map(\.0))
                if !new.isEmpty {
                    self.say(new.count == 1 ? "Filen är inte sparad i Kodbox" : "\(new.count) filer är inte sparade i Kodbox",
                             new.prefix(8).map { "\($0.0): \($0.1)" }.joined(separator: "\n") +
                             "\n\nDin version syns bara på din egen dator. När du kopplar från flyttas den till mappen ”\((rescue as NSString).lastPathComponent)”.")
                }
            }
        }
    }

    /// unmount väntar in det som ska skickas och kopplar från. Falskt
    /// betyder att användaren ångrade sig.
    func unmount() -> Bool {
        var refused: [Waiting] = []
        var rounds = 0
        usleep(500_000) // det som just sparades ska hinna hamna i kön
        while isMounted(), let q = queue() {
            refused = q.filter { refusal($0) != nil }
            let left = q.count - refused.count
            if left == 0 { break }
            rounds += 1
            if rounds % 60 == 0 {
                switch onMain({ self.ask("Allt är inte skickat än", "\(left) kvar. Kopplar du från nu ligger de kvar på datorn och skickas nästa gång du monterar.", ["Vänta", "Koppla från ändå", "Avbryt"]) }) {
                case 0: break
                case 1: rounds = -1
                default: return false
                }
                if rounds == -1 { break }
            }
            usleep(500_000)
        }
        while isMounted(), run("/sbin/umount", [mountPoint]).status != 0 {
            switch onMain({ self.ask("Disken används", "Stäng filer som är öppna från mappen Kodbox och försök igen.", ["Försök igen", "Koppla från ändå", "Avbryt"]) }) {
            case 0: continue
            case 1: run("/sbin/umount", ["-f", mountPoint])
            default: return false
            }
        }
        if let p = rclone, p.isRunning {
            p.terminate()
            p.waitUntilExit()
        } else {
            run("/usr/bin/curl", ["-s", "-m", "5", "-X", "POST", "--unix-socket", socketPath, "http://localhost/core/quit"])
        }
        save(refused)
        return true
    }

    /// save flyttar det Kodbox nekade ur rclones cache till en vanlig
    /// mapp. Annars skulle rclone försöka igen varje gång, och disken
    /// visa en version som inte finns i Kodbox.
    func save(_ refused: [Waiting]) {
        for w in refused {
            let from = cache + "/vfs/kodbox/" + w.name
            let to = rescue + "/" + w.name
            let dir = (to as NSString).deletingLastPathComponent
            try? files.createDirectory(atPath: dir, withIntermediateDirectories: true)
            var target = to, n = 2
            while files.fileExists(atPath: target) {
                let ext = (to as NSString).pathExtension
                target = (to as NSString).deletingPathExtension + " \(n)" + (ext.isEmpty ? "" : "." + ext)
                n += 1
            }
            if (try? files.moveItem(atPath: from, toPath: target)) != nil {
                try? files.removeItem(atPath: cache + "/vfsMeta/kodbox/" + w.name)
            }
        }
        if !refused.isEmpty { DispatchQueue.main.async { NSWorkspace.shared.open(URL(fileURLWithPath: rescue)) } }
    }

    func openFolder() { NSWorkspace.shared.open(URL(fileURLWithPath: mountPoint)) }

    func onMain<T>(_ f: @escaping () -> T) -> T { DispatchQueue.main.sync(execute: f) }

    func say(_ title: String, _ text: String) { _ = ask(title, text, ["OK"]) }

    func ask(_ title: String, _ text: String, _ buttons: [String]) -> Int {
        let a = NSAlert()
        a.messageText = title
        a.informativeText = text
        buttons.forEach { a.addButton(withTitle: $0) }
        if env["KODBOX_TEST"] != nil { // utan rutor, för prov
            print("RUTA: \(title) | \(text.replacingOccurrences(of: "\n", with: " / "))")
            fflush(stdout)
            return 0
        }
        NSApp.activate(ignoringOtherApps: true)
        return a.runModal().rawValue - NSApplication.ModalResponse.alertFirstButtonReturn.rawValue
    }
}

let app = NSApplication.shared
let delegate = App()
app.delegate = delegate
app.setActivationPolicy(.regular)
let bar = NSMenu(), item = NSMenuItem(), menu = NSMenu()
menu.addItem(withTitle: "Koppla från och avsluta", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
item.submenu = menu
bar.addItem(item)
app.mainMenu = bar
app.run()
