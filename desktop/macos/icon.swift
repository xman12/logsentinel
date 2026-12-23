import AppKit

let output = URL(fileURLWithPath:CommandLine.arguments[1])
for size in [16,32,128,256,512] {
    for scale in [1,2] {
        let n=size*scale
        let image=NSBitmapImageRep(bitmapDataPlanes:nil,pixelsWide:n,pixelsHigh:n,bitsPerSample:8,samplesPerPixel:4,hasAlpha:true,isPlanar:false,colorSpaceName:.deviceRGB,bytesPerRow:0,bitsPerPixel:0)!
        NSGraphicsContext.saveGraphicsState()
        let context=NSGraphicsContext(bitmapImageRep:image)!
        NSGraphicsContext.current=context
        context.cgContext.scaleBy(x:CGFloat(n)/100,y:CGFloat(n)/100)
        let shape=NSBezierPath(roundedRect:NSRect(x:7,y:7,width:86,height:86),xRadius:20,yRadius:20)
        NSGradient(starting:NSColor(srgbRed:0.42,green:0.37,blue:1,alpha:1),
                   ending:NSColor(srgbRed:0.14,green:0.1,blue:0.53,alpha:1))!.draw(in:shape,angle:-75)
        let wave=NSBezierPath()
        wave.move(to:NSPoint(x:20,y:49))
        for (x,y) in [(34,49),(43,73),(56,27),(65,49),(80,49)] {
            wave.line(to:NSPoint(x:x,y:y))
        }
        wave.lineWidth=6
        wave.lineCapStyle = .round
        wave.lineJoinStyle = .round
        NSColor.white.setStroke()
        wave.stroke()
        NSGraphicsContext.restoreGraphicsState()
        let suffix=scale==2 ? "@2x":""
        try image.representation(using:.png,properties:[:])!.write(to:output.appendingPathComponent("icon_\(size)x\(size)\(suffix).png"))
    }
}
