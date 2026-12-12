// 生成 App 图标：clang -fobjc-arc -framework Cocoa scripts/mkicon.m logo_darwin.m -I. -o /tmp/mkicon && /tmp/mkicon build/darwin/AppIcon.icns
// （build.sh 发现没有 AppIcon.icns 时会自动做）
#import <Cocoa/Cocoa.h>
#import "logo_darwin.h"

static void writePNG(NSImage *img, int px, NSString *path) {
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:px pixelsHigh:px
        bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSCalibratedRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
    rep.size = NSMakeSize(px, px);
    [NSGraphicsContext saveGraphicsState];
    [NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:rep]];
    [img drawInRect:NSMakeRect(0, 0, px, px)];
    [NSGraphicsContext restoreGraphicsState];
    [[rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:path atomically:YES];
}

int main(int argc, const char *argv[]) {
    @autoreleasepool {
        if (argc < 2) { fprintf(stderr, "用法：mkicon 输出.icns\n"); return 2; }
        NSString *out = [NSString stringWithUTF8String:argv[1]];
        NSString *set = [NSTemporaryDirectory() stringByAppendingPathComponent:@"AppIcon.iconset"];
        [[NSFileManager defaultManager] removeItemAtPath:set error:nil];
        [[NSFileManager defaultManager] createDirectoryAtPath:set withIntermediateDirectories:YES attributes:nil error:nil];
        for (NSNumber *n in @[@16, @32, @128, @256, @512]) {
            int s = n.intValue;
            writePNG(lb_app_icon_image(s), s, [set stringByAppendingFormat:@"/icon_%dx%d.png", s, s]);
            writePNG(lb_app_icon_image(s * 2), s * 2, [set stringByAppendingFormat:@"/icon_%dx%d@2x.png", s, s]);
        }
        NSTask *t = [NSTask launchedTaskWithLaunchPath:@"/usr/bin/iconutil" arguments:@[@"-c", @"icns", set, @"-o", out]];
        [t waitUntilExit];
        return t.terminationStatus;
    }
}
