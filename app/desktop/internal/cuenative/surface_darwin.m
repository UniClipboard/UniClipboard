#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#import <CoreText/CoreText.h>
#import "cue_darwin.h"
#import "_cgo_export.h"

static const CGFloat pillHeight = 44;

@interface UnicCuePanel : NSPanel
@end
@implementation UnicCuePanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

@interface UnicCueView : NSView
@property(nonatomic) BOOL drew;
@property(nonatomic) NSUInteger generation;
@end

@interface UnicCueButton : NSAccessibilityElement
@property(nonatomic, weak) UnicCueView *owner;
@property(nonatomic) NSUInteger generation;
@property(nonatomic) int index;
@end

@implementation UnicCueButton
- (BOOL)accessibilityPerformPress {
    UnicCueView *owner = self.owner;
    if (!owner.window || owner.generation != self.generation) return NO;
    return goCuePress((uintptr_t)(__bridge void *)owner.window,self.index);
}
@end

@implementation UnicCueView
- (BOOL)isFlipped { return YES; }
- (BOOL)isAccessibilityElement { return YES; }
- (NSString *)accessibilityRole { return NSAccessibilityToolbarRole; }
- (NSArray *)accessibilityChildren {
    if (!self.window || !NSThread.isMainThread) return @[];
    NSMutableArray *children = [NSMutableArray array];
    for (int i=0; i<4; i++) {
        double x=0, width=0;
        char *label = goCueButton((uintptr_t)(__bridge void *)self.window,i,&x,&width);
        if (!label) continue;
        CGFloat h = i==3 ? 30 : 32;
        NSRect bounds = NSMakeRect(x,(pillHeight-h)/2,width,h);
        NSRect frame = [self.window convertRectToScreen:[self convertRect:bounds toView:nil]];
        UnicCueButton *button = [UnicCueButton accessibilityElementWithRole:NSAccessibilityButtonRole
            frame:frame label:@(label) parent:self];
        free(label);
        button.generation = self.generation;
        button.owner = self;
        button.index = i;
        [children addObject:button];
    }
    return children;
}
- (NSView *)hitTest:(NSPoint)point {
    if (NSHeight(self.bounds)>pillHeight) return [super hitTest:point];
    NSPoint local = [self convertPoint:point fromView:self.superview];
    CGFloat dx = MAX(0,MAX(pillHeight/2-local.x,local.x-NSWidth(self.bounds)+pillHeight/2));
    CGFloat dy = local.y-pillHeight/2;
    return dx*dx+dy*dy <= pillHeight*pillHeight/4 ? [super hitTest:point] : nil;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (void)drawRect:(NSRect)dirty {
    NSPanel *panel = (NSPanel *)self.window;
    if (!panel) return;
    CGContextRef ctx = NSGraphicsContext.currentContext.CGContext;
    CGContextClearRect(ctx, dirty);
    CGContextSaveGState(ctx);
    CGPathRef path = CGPathCreateWithRoundedRect(self.bounds, pillHeight / 2, pillHeight / 2, NULL);
    CGContextAddPath(ctx, path);
    CGPathRelease(path);
    CGContextClip(ctx);
    CGContextSetLineCap(ctx, kCGLineCapRound);
    self.drew = goCueDraw((uintptr_t)(__bridge void *)panel, (uintptr_t)ctx, NSMinX(dirty) >= NSWidth(self.bounds)-40);
    CGContextRestoreGState(ctx);
}
- (void)pointer:(NSEvent *)event kind:(int)kind {
    NSPoint p = [self convertPoint:event.locationInWindow fromView:nil];
    goCuePointer((uintptr_t)(__bridge void *)self.window, kind, p.x, p.y);
}
- (void)mouseEntered:(NSEvent *)e { [self pointer:e kind:0]; }
- (void)mouseMoved:(NSEvent *)e { [self pointer:e kind:0]; }
- (void)mouseDragged:(NSEvent *)e { [self pointer:e kind:0]; }
- (void)mouseDown:(NSEvent *)e { [self pointer:e kind:1]; }
- (void)mouseUp:(NSEvent *)e { [self pointer:e kind:2]; }
- (void)mouseExited:(NSEvent *)e { [self pointer:e kind:3]; }
@end

CuePlacement cue_placement(double width, double h, int side) {
    @autoreleasepool {
        NSScreen *screen = NSScreen.screens.firstObject;
        NSRect visible = screen.visibleFrame;
        if (visible.size.width < 180 || visible.size.height < h) return (CuePlacement){0};
        width = MIN(width, visible.size.width);
        NSAppearanceName name = [NSApp.effectiveAppearance bestMatchFromAppearancesWithNames:
                                  @[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
        CGFloat x = floor(NSMidX(visible)-width/2);
        CGFloat gap = MIN(20,visible.size.width-width);
        if (side<0) x=NSMinX(visible)+gap;
        if (side>0) x=NSMaxX(visible)-gap-width;
        return (CuePlacement){x, MIN(NSMinY(visible)+(side?20:48),NSMaxY(visible)-h),
                              width,screen.backingScaleFactor,h,[name isEqualToString:NSAppearanceNameDarkAqua]};
    }
}

uintptr_t cue_panel(CuePlacement p) {
    @autoreleasepool {
        NSRect frame = NSMakeRect(p.x,p.y,p.width,p.height);
        NSPanel *panel = [[UnicCuePanel alloc] initWithContentRect:frame
                styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                  backing:NSBackingStoreBuffered defer:YES];
        if (!panel) return 0;
        panel.releasedWhenClosed = NO;
        panel.opaque = NO;
        panel.backgroundColor = NSColor.clearColor;
        panel.hidesOnDeactivate = NO;
        panel.hasShadow = YES;
        panel.animationBehavior = NSWindowAnimationBehaviorNone;
        panel.level = NSStatusWindowLevel;
        panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
             NSWindowCollectionBehaviorTransient | NSWindowCollectionBehaviorIgnoresCycle |
             NSWindowCollectionBehaviorFullScreenAuxiliary;
        panel.acceptsMouseMovedEvents = YES;
        UnicCueView *view = [[UnicCueView alloc] initWithFrame:NSMakeRect(0,0,p.width,p.height)];
        [view addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect
            options:NSTrackingActiveAlways | NSTrackingInVisibleRect | NSTrackingMouseMoved | NSTrackingMouseEnteredAndExited
            owner:view userInfo:nil]];
        panel.contentView = view;
        return (uintptr_t)CFBridgingRetain(panel);
    }
}

bool cue_present(uintptr_t ref, CuePlacement p, bool changed, bool countdown) {
    @autoreleasepool {
        NSPanel *panel = (__bridge NSPanel *)(void *)ref;
        UnicCueView *view = (UnicCueView *)panel.contentView;
        NSRect frame = NSMakeRect(p.x,p.y,p.width,p.height);
        if (!NSEqualRects(frame, panel.frame)) [panel setFrame:frame display:NO];
        if (countdown) [view setNeedsDisplayInRect:NSMakeRect(p.width-37,6,32,32)];
        else view.needsDisplay = YES;
        if (changed || !panel.visible) {
            view.generation++;
            view.drew = NO;
            if (!panel.visible) [panel orderFrontRegardless];
            [panel displayIfNeeded];
            [CATransaction flush];
        }
        return view.drew && panel.visible && !panel.keyWindow;
    }
}

void cue_progress(uintptr_t ref, double opacity) {
    NSPanel *panel = (__bridge NSPanel *)(void *)ref;
    if (!NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion && panel.alphaValue != opacity)
        panel.alphaValue = opacity;
    [panel.contentView setNeedsDisplayInRect:NSMakeRect(NSWidth(panel.contentView.bounds)-38, 4, 36, 36)];
}

void cue_invalidate(uintptr_t ref) {
    NSPanel *panel = (__bridge NSPanel *)(void *)ref;
    panel.alphaValue = 1;
    panel.contentView.needsDisplay = YES;
}

void cue_close(uintptr_t ref) {
    @autoreleasepool {
        NSPanel *panel = CFBridgingRelease((void *)ref);
        [panel orderOut:nil];
        panel.contentView = nil;
        [panel close];
    }
}

static void setInk(CGContextRef ctx, uint32_t c) {
    CGFloat r = (c >> 24)/255., g = ((c >> 16)&255)/255.;
    CGFloat b = ((c >> 8)&255)/255., a = (c&255)/255.;
    CGContextSetRGBFillColor(ctx,r,g,b,a);
    CGContextSetRGBStrokeColor(ctx,r,g,b,a);
}

void cue_box(uintptr_t ref, double x, double y, double w, double h, double r, double stroke, uint32_t color) {
    CGContextRef ctx = (CGContextRef)ref;
    setInk(ctx,color);
    CGRect rect = CGRectMake(x,y,w,h);
    if (r > 0) {
        CGPathRef path = CGPathCreateWithRoundedRect(rect,r,r,NULL);
        CGContextAddPath(ctx,path);
        CGPathRelease(path);
    } else {
        CGContextAddRect(ctx,rect);
    }
    if (stroke > 0) {
        CGContextSetLineWidth(ctx,stroke);
        CGContextStrokePath(ctx);
    } else {
        CGContextFillPath(ctx);
    }
}

void cue_line(uintptr_t ref, double x, double y, double x2, double y2, uint32_t color) {
    CGContextRef ctx = (CGContextRef)ref;
    setInk(ctx,color);
    CGContextSetLineWidth(ctx,1.35);
    CGContextMoveToPoint(ctx,x,y);
    CGContextAddLineToPoint(ctx,x2,y2);
    CGContextStrokePath(ctx);
}

void cue_arc(uintptr_t ref, double x, double y, double r, double fraction, uint32_t color) {
    if (fraction <= 0) return;
    CGContextRef ctx = (CGContextRef)ref;
    setInk(ctx,color);
    CGContextSetLineWidth(ctx,1.8);
    CGContextAddArc(ctx,x,y,r,-M_PI_2,-M_PI_2 + 2*M_PI*fraction,false);
    CGContextStrokePath(ctx);
}

// Keep text layout in Core Text. Drawing an attributed string through a
// text view would initialize an editor stack in the resident process.
static CTLineRef cueLine(NSString *s, NSDictionary *attrs) {
    return CTLineCreateWithAttributedString((__bridge CFAttributedStringRef)
          [[NSAttributedString alloc] initWithString:s attributes:attrs]);
}

void cue_label(uintptr_t ref, const void *bytes, size_t n, double x, double y, double width, double size, uint32_t c, bool center) {
    CGContextRef ctx = (CGContextRef)ref;
    @autoreleasepool {
        NSString *s = [[NSString alloc] initWithBytes:bytes length:n encoding:NSUTF8StringEncoding];
        if (!s) return;
        NSFont *font = CFBridgingRelease(CTFontCreateUIFontForLanguage(kCTFontUIFontSystem, size, NULL));
        if (!font) return;
        NSDictionary *attrs = @{(__bridge NSString *)kCTFontAttributeName:font,
                                (__bridge NSString *)kCTForegroundColorFromContextAttributeName:@YES};
        CTLineRef line = cueLine(s,attrs);
        CGFloat w = CTLineGetTypographicBounds(line,NULL,NULL,NULL);
        if (w > width) {
            CTLineRef token = cueLine(@"…",attrs);
            CTLineRef truncated = CTLineCreateTruncatedLine(line,width,kCTLineTruncationEnd,token);
            CFRelease(token);
            CFRelease(line);
            if (!truncated) return;
            line = truncated;
            w = CTLineGetTypographicBounds(line,NULL,NULL,NULL);
        }
        CGContextSaveGState(ctx);
        setInk(ctx,c);
        CGContextSetTextMatrix(ctx,CGAffineTransformIdentity);
        CGContextTranslateCTM(ctx,x+(center?(width-w)/2:0),round(y+(font.ascender+font.descender)/2));
        CGContextScaleCTM(ctx,1,-1);
        CGContextSetTextPosition(ctx,0,0);
        CTLineDraw(line,ctx);
        CGContextRestoreGState(ctx);
        CFRelease(line);
    }
}

// The first frame and the AppKit window can be prepared in parallel.
// Only immutable pixels cross threads. The window owns no image cache.
uintptr_t cue_pixels(double width, double scale) {
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    if (!cs) return 0;
    CGContextRef ctx = CGBitmapContextCreate(NULL,width*scale,pillHeight*scale,8,0,cs,
        kCGImageAlphaPremultipliedFirst | kCGBitmapByteOrder32Little);
    CGColorSpaceRelease(cs);
    if (!ctx) return 0;
    CGContextTranslateCTM(ctx,0,pillHeight*scale);
    CGContextScaleCTM(ctx,scale,-scale);
    CGContextSetLineCap(ctx,kCGLineCapRound);
    return (uintptr_t)ctx;
}

uintptr_t cue_snapshot(uintptr_t bitmap) {
    CGContextRef ctx = (CGContextRef)bitmap;
    CGImageRef pixels = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    return (uintptr_t)pixels;
}

void cue_blit(uintptr_t target, uintptr_t image, double width) {
    CGContextRef ctx = (CGContextRef)target;
    CGContextSaveGState(ctx);
    CGContextTranslateCTM(ctx,0,pillHeight);
    CGContextScaleCTM(ctx,1,-1);
    CGContextDrawImage(ctx,CGRectMake(0,0,width,pillHeight),(CGImageRef)image);
    CGContextRestoreGState(ctx);
}

void cue_drop(uintptr_t image) {
    if (image) CGImageRelease((CGImageRef)image);
}
