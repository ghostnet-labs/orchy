// Draws orchy's icon, the header's ring and dot on its charcoal, as an iconset.
// Only needed when it changes:
//   swift mac/icon.swift /tmp/orchy.iconset && iconutil -c icns -o mac/orchy.icns /tmp/orchy.iconset
import AppKit

let out = URL(fileURLWithPath: CommandLine.arguments[1])
try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
let lime = NSColor(srgbRed: 0xD4 / 255, green: 1, blue: 0x3F / 255, alpha: 1)

for points in [16, 32, 128, 256, 512] {
    for scale in [1, 2] {
        let px = CGFloat(points * scale)
        let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(px), pixelsHigh: Int(px), bitsPerSample: 8, samplesPerPixel: 4,
                                      hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
        NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: bitmap)
        let tile = NSRect(x: 0, y: 0, width: px, height: px).insetBy(dx: px * 0.098, dy: px * 0.098)
        NSColor(srgbRed: 0x0E / 255, green: 0x10 / 255, blue: 0x13 / 255, alpha: 1).setFill()
        NSBezierPath(roundedRect: tile, xRadius: px * 0.18, yRadius: px * 0.18).fill()
        let ring = NSBezierPath(ovalIn: tile.insetBy(dx: px * 0.18, dy: px * 0.18))
        ring.lineWidth = px * 0.055
        NSColor.white.setStroke()
        ring.stroke()
        lime.setFill()
        NSBezierPath(ovalIn: tile.insetBy(dx: px * 0.31, dy: px * 0.31)).fill()
        let name = "icon_\(points)x\(points)\(scale == 2 ? "@2x" : "").png"
        try bitmap.representation(using: .png, properties: [:])!.write(to: out.appendingPathComponent(name))
    }
}
