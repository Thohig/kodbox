// Ritar appens ikon: swift ikon.swift <fil.png>
import AppKit

let size = 1024.0
let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size), pixelsHigh: Int(size), bitsPerSample: 8, samplesPerPixel: 4,
                           hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
let tile = NSBezierPath(roundedRect: NSRect(x: 100, y: 100, width: 824, height: 824), xRadius: 185, yRadius: 185)
NSGradient(starting: NSColor(red: 0.16, green: 0.19, blue: 0.28, alpha: 1), ending: NSColor(red: 0.06, green: 0.07, blue: 0.12, alpha: 1))!.draw(in: tile, angle: -90)
func draw(_ s: String, _ points: Double, _ color: NSColor, _ x: Double, _ y: Double) {
    (s as NSString).draw(at: NSPoint(x: x, y: y), withAttributes: [.font: NSFont.monospacedSystemFont(ofSize: points, weight: .bold), .foregroundColor: color])
}
draw("K", 560, .white, 215, 190)
NSColor(red: 0.36, green: 0.85, blue: 0.62, alpha: 1).setFill()
NSBezierPath(rect: NSRect(x: 590, y: 330, width: 210, height: 60)).fill()
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: CommandLine.arguments[1]))
