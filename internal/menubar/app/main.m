#import <Cocoa/Cocoa.h>

static NSString *const kDarkMatterExplain =
    @"Dark Matter: a large folder not matched by SpaceGuard's built-in rules — likely a new or custom workflow. Ask your agent to inspect it.";

// MARK: - Adaptive Palette (resolved per effectiveAppearance; never a fixed neon sRGB)

static BOOL SGIsDark(NSAppearance *a) {
    NSAppearanceName n = [a bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
    return [n isEqualToString:NSAppearanceNameDarkAqua];
}

static NSColor *SGRGB(CGFloat r, CGFloat g, CGFloat b, CGFloat a) {
    return [NSColor colorWithSRGBRed:r green:g blue:b alpha:a];
}

static NSColor *SGDyn(NSColor *light, NSColor *dark) {
    return [NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *a) {
        return SGIsDark(a) ? dark : light;
    }];
}

// Grounded coral-red: soft on dark, deep brick on light — never fluorescent.
static NSColor *SGRed(void)        { return SGDyn(SGRGB(0.78, 0.20, 0.17, 1.0), SGRGB(0.93, 0.42, 0.38, 1.0)); }
static NSColor *SGRedFill(void)    { return SGDyn(SGRGB(0.86, 0.24, 0.20, 0.085), SGRGB(0.86, 0.30, 0.26, 0.22)); }
static NSColor *SGOrange(void)     { return SGDyn(SGRGB(0.74, 0.40, 0.04, 1.0), SGRGB(0.95, 0.64, 0.30, 1.0)); }
static NSColor *SGOrangeFill(void) { return SGDyn(SGRGB(0.95, 0.60, 0.10, 0.12), SGRGB(0.95, 0.62, 0.25, 0.16)); }
static NSColor *SGGreen(void)      { return SGDyn(SGRGB(0.13, 0.54, 0.26, 1.0), SGRGB(0.42, 0.82, 0.50, 1.0)); }
static NSColor *SGGreenFill(void)  { return SGDyn(SGRGB(0.20, 0.65, 0.33, 0.12), SGRGB(0.35, 0.80, 0.45, 0.16)); }
static NSColor *SGPurple(void)     { return SGDyn(SGRGB(0.50, 0.28, 0.78, 1.0), SGRGB(0.78, 0.60, 0.98, 1.0)); }
static NSColor *SGPurpleFill(void) { return SGDyn(SGRGB(0.55, 0.30, 0.85, 0.11), SGRGB(0.62, 0.42, 0.92, 0.22)); }
// Neutral surfaces
static NSColor *SGCardFill(void)   { return SGDyn(SGRGB(0, 0, 0, 0.045), SGRGB(1, 1, 1, 0.065)); }
static NSColor *SGRowOpen(void)    { return SGDyn(SGRGB(0, 0, 0, 0.04), SGRGB(1, 1, 1, 0.055)); }
static NSColor *SGBadgeFill(void)  { return SGDyn(SGRGB(0, 0, 0, 0.06), SGRGB(1, 1, 1, 0.10)); }
static NSColor *SGTrack(void)      { return SGDyn(SGRGB(0, 0, 0, 0.08), SGRGB(1, 1, 1, 0.10)); }
// Opaque-ish ground over the popover material so bright windows behind can't wash it out.
static NSColor *SGGround(void)     { return SGDyn(SGRGB(0.972, 0.972, 0.976, 0.84), SGRGB(0.135, 0.135, 0.145, 0.86)); }
static NSColor *SGPanelEdge(void)  { return SGDyn(SGRGB(0, 0, 0, 0.16), SGRGB(1, 1, 1, 0.16)); }

// MARK: - Hairline Pill Button

@interface SGPillButton : NSButton
@property (strong) NSColor *pillTint;
@property (assign) BOOL isDangerFill;
@property (assign) BOOL isCopied;
@property (assign) BOOL hovered;
@property (strong) NSTrackingArea *trackArea;
@end

@implementation SGPillButton
- (instancetype)initWithFrame:(NSRect)frame {
    if ((self = [super initWithFrame:frame])) {
        self.bordered = NO;
        self.wantsLayer = YES;
        self.layerContentsRedrawPolicy = NSViewLayerContentsRedrawOnSetNeedsDisplay;
        self.focusRingType = NSFocusRingTypeNone;
        self.font = [NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
    }
    return self;
}

// Disable vibrancy so button fills and labels stay high-contrast over the popover material.
- (BOOL)allowsVibrancy { return NO; }

- (NSEdgeInsets)alignmentRectInsets { return NSEdgeInsetsZero; }

- (NSSize)intrinsicContentSize {
    NSSize ts = [self.title sizeWithAttributes:@{NSFontAttributeName: self.font}];
    return NSMakeSize(ceil(ts.width) + 22.0, 22.0);
}

- (void)setTitle:(NSString *)title {
    [super setTitle:title];
    [self invalidateIntrinsicContentSize];
}

- (void)viewDidChangeEffectiveAppearance {
    [super viewDidChangeEffectiveAppearance];
    self.needsDisplay = YES;
}

- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (self.trackArea) [self removeTrackingArea:self.trackArea];
    self.trackArea = [[NSTrackingArea alloc] initWithRect:self.bounds
                                                  options:(NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect)
                                                    owner:self userInfo:nil];
    [self addTrackingArea:self.trackArea];
}

- (void)mouseEntered:(NSEvent *)event { self.hovered = YES; self.needsDisplay = YES; }
- (void)mouseExited:(NSEvent *)event { self.hovered = NO; self.needsDisplay = YES; }

- (void)drawRect:(NSRect)dirtyRect {
    // Resolve explicitly against this view's appearance: solid, deterministic colors, no CGColor guessing.
    BOOL dark = SGIsDark(self.effectiveAppearance);
    BOOL pressed = self.cell.isHighlighted;
    BOOL hov = self.hovered && self.enabled;
    NSColor *fill, *stroke, *text;

    if (self.isCopied) {
        fill   = dark ? SGRGB(0.35, 0.80, 0.45, 0.16) : SGRGB(0.20, 0.65, 0.33, 0.12);
        stroke = dark ? SGRGB(0.42, 0.82, 0.50, 0.45) : SGRGB(0.13, 0.54, 0.26, 0.40);
        text   = dark ? SGRGB(0.50, 0.86, 0.57, 1.0)  : SGRGB(0.11, 0.48, 0.22, 1.0);
    } else if (self.isDangerFill) {
        CGFloat k = pressed ? 0.88 : (hov ? 1.06 : 1.0);
        fill   = dark ? SGRGB(0.80 * k, 0.30 * k, 0.27 * k, 1.0) : SGRGB(0.78 * k, 0.22 * k, 0.19 * k, 1.0);
        stroke = nil;
        text   = SGRGB(1, 1, 1, 0.96);
    } else if (dark) {
        fill   = SGRGB(1, 1, 1, pressed ? 0.17 : (hov ? 0.13 : 0.085));
        stroke = SGRGB(1, 1, 1, hov ? 0.27 : 0.19);
        text   = self.pillTint ?: SGRGB(1, 1, 1, 0.92);
    } else {
        fill   = pressed ? SGRGB(0.92, 0.92, 0.93, 1.0) : SGRGB(1, 1, 1, hov ? 1.0 : 0.82);
        stroke = SGRGB(0, 0, 0, hov ? 0.20 : 0.14);
        text   = self.pillTint ?: SGRGB(0, 0, 0, 0.84);
    }
    if (!self.enabled) text = [text colorWithAlphaComponent:text.alphaComponent * 0.45];

    // Pixel-crisp 1pt hairline: inset by half the stroke so it lands on whole pixels at 1x and 2x.
    NSRect r = NSInsetRect(self.bounds, 0.5, 0.5);
    NSBezierPath *shape = [NSBezierPath bezierPathWithRoundedRect:r xRadius:5.5 yRadius:5.5];
    [fill setFill];
    [shape fill];
    if (stroke) {
        shape.lineWidth = 1.0;
        [stroke setStroke];
        [shape stroke];
    }

    NSDictionary *attrs = @{NSFontAttributeName: self.font, NSForegroundColorAttributeName: text};
    NSSize ts = [self.title sizeWithAttributes:attrs];
    NSRect tr = NSMakeRect((NSWidth(self.bounds) - ts.width) / 2.0, (NSHeight(self.bounds) - ts.height) / 2.0,
                           ceil(ts.width), ceil(ts.height));
    tr = [self backingAlignedRect:tr options:(NSAlignMinXNearest | NSAlignMinYNearest | NSAlignWidthOutward | NSAlignHeightOutward)];
    [self.title drawAtPoint:tr.origin withAttributes:attrs];
}
@end

// MARK: - Sparkline NSView (pure CoreGraphics / NSBezierPath)

@interface SGSparklineView : NSView
@property (strong) NSArray<NSNumber *> *points;
@property (strong) NSColor *strokeColor;
@end

@implementation SGSparklineView
- (void)drawRect:(NSRect)dirtyRect {
    [super drawRect:dirtyRect];
    NSRect b = self.bounds;
    NSColor *col = self.strokeColor ?: [NSColor secondaryLabelColor];
    if (self.points.count < 2) {
        NSBezierPath *line = [NSBezierPath bezierPath];
        [line moveToPoint:NSMakePoint(2, NSMidY(b))];
        [line lineToPoint:NSMakePoint(b.size.width - 2, NSMidY(b))];
        CGFloat dash[2] = {3.0, 3.0};
        [line setLineDash:dash count:2 phase:0];
        line.lineWidth = 1.0;
        [[NSColor tertiaryLabelColor] setStroke];
        [line stroke];
        return;
    }

    CGFloat pad = 3.0;
    CGFloat w = b.size.width - 6.0;
    CGFloat h = b.size.height - pad * 2.0;
    CGFloat step = w / (CGFloat)(self.points.count - 1);

    NSBezierPath *path = [NSBezierPath bezierPath];
    path.lineWidth = 1.5;
    path.lineCapStyle = NSLineCapStyleRound;
    path.lineJoinStyle = NSLineJoinStyleRound;

    NSPoint lastPt = NSZeroPoint;
    for (NSUInteger i = 0; i < self.points.count; i++) {
        double v = self.points[i].doubleValue;
        if (v < 0) v = 0;
        if (v > 1) v = 1;
        NSPoint pt = NSMakePoint(2.0 + (CGFloat)i * step, pad + (CGFloat)v * h);
        if (i == 0) [path moveToPoint:pt];
        else [path lineToPoint:pt];
        lastPt = pt;
    }
    [[col colorWithAlphaComponent:0.92] setStroke];
    [path stroke];

    [col setFill];
    [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(lastPt.x - 2.2, lastPt.y - 2.2, 4.4, 4.4)] fill];
}
@end

// MARK: - Thin Capacity Bar NSView

@interface SGCapacityBarView : NSView
@property (assign) double usedFraction;
@property (strong) NSColor *fillColor;
@end

@implementation SGCapacityBarView
- (void)drawRect:(NSRect)dirtyRect {
    [super drawRect:dirtyRect];
    NSRect b = self.bounds;
    CGFloat r = b.size.height / 2.0;
    [SGTrack() setFill];
    [[NSBezierPath bezierPathWithRoundedRect:b xRadius:r yRadius:r] fill];

    double frac = MAX(0.02, MIN(1.0, self.usedFraction));
    NSRect fillRect = NSMakeRect(0, 0, b.size.width * frac, b.size.height);
    [(self.fillColor ?: [NSColor secondaryLabelColor]) setFill];
    [[NSBezierPath bezierPathWithRoundedRect:fillRect xRadius:r yRadius:r] fill];
}
@end

// MARK: - Rounded Card Container & Flipped View

@interface SGCardView : NSView
@property (strong) NSColor *cardBg;
@property (strong) NSColor *cardBorder;
@property (assign) CGFloat borderWidth;
@property (assign) CGFloat cornerRadius;
@end

@implementation SGCardView
- (BOOL)wantsUpdateLayer { return YES; }
- (void)updateLayer {
    NSColor *bg = self.cardBg ?: SGCardFill();
    NSColor *bd = self.cardBorder;
    // Dynamic NSColor -> CGColor must resolve under this view's appearance or it freezes/turns muddy.
    [self.effectiveAppearance performAsCurrentDrawingAppearance:^{
        self.layer.backgroundColor = bg.CGColor;
        self.layer.borderColor = bd ? bd.CGColor : NULL;
    }];
    self.layer.borderWidth = bd ? (self.borderWidth > 0 ? self.borderWidth : 1.0) : 0.0;
    self.layer.cornerRadius = self.cornerRadius > 0 ? self.cornerRadius : 8.0;
    self.layer.cornerCurve = @"continuous";
}
- (void)viewDidChangeEffectiveAppearance {
    [super viewDidChangeEffectiveAppearance];
    self.needsDisplay = YES;
}
@end

@interface SGFlippedView : NSView
@end
@implementation SGFlippedView
- (BOOL)isFlipped { return YES; }
@end

// MARK: - Non-Activating Borderless Panel

@interface SGPanel : NSPanel
@property (copy) void (^onEscape)(void);
@end
@implementation SGPanel
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)canBecomeMainWindow { return NO; }
- (void)cancelOperation:(id)sender {
    if (self.onEscape) self.onEscape();
}
@end

// MARK: - SpaceGuard Menu Bar Controller (AppKit)

@interface SpaceGuardApp : NSObject <NSApplicationDelegate>
@property (strong) NSStatusItem *statusItem;
@property (strong) SGPanel *panel;
@property (strong) NSVisualEffectView *bgView;
@property (strong) NSStackView *rootStack;
@property (strong) NSString *binaryPath;
@property (strong) NSDictionary *snap;
@property (strong) NSDate *lastFetchAt;
@property (strong) NSTimer *pollTimer;
@property (strong) id globalClickMonitor;
@property (strong) id localKeyMonitor;

@property (assign) BOOL showAll;
@property (assign) BOOL expandReceipt;
@property (strong) NSString *expandedItemID;
@property (strong) NSString *copiedKey;
@property (assign) BOOL confirmBallast;
@property (assign) BOOL busy;
@property (strong) NSString *bannerText;
@property (assign) BOOL bannerBusy;
@end

@implementation SpaceGuardApp

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    NSString *p = [[NSBundle mainBundle] objectForInfoDictionaryKey:@"SpaceGuardBinaryPath"];
    if (p.length > 0 && [[NSFileManager defaultManager] isExecutableFileAtPath:p]) {
        self.binaryPath = p;
    } else {
        NSString *local = [NSHomeDirectory() stringByAppendingPathComponent:@".local/bin/spaceguard"];
        self.binaryPath = [[NSFileManager defaultManager] isExecutableFileAtPath:local] ? local : @"/usr/local/bin/spaceguard";
    }

    self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength];
    NSStatusBarButton *btn = self.statusItem.button;
    btn.target = self;
    btn.action = @selector(togglePanel:);
    btn.imagePosition = NSImageOnly;
    [btn sendActionOn:NSEventMaskLeftMouseDown];
    btn.image = [self statusIconForState:@"healthy"];
    btn.toolTip = @"SpaceGuard — Loading…";

    [self buildPanel];
    [self refreshSnapshotForce:YES];

    self.pollTimer = [NSTimer scheduledTimerWithTimeInterval:60.0 target:self selector:@selector(pollTick) userInfo:nil repeats:YES];
}

- (void)pollTick {
    [self refreshSnapshotForce:NO];
}

- (void)buildPanel {
    NSRect frame = NSMakeRect(0, 0, 364, 380);
    self.panel = [[SGPanel alloc] initWithContentRect:frame
                                            styleMask:(NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel)
                                              backing:NSBackingStoreBuffered
                                                defer:NO];
    self.panel.level = NSPopUpMenuWindowLevel;
    self.panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorTransient;
    self.panel.opaque = NO;
    self.panel.backgroundColor = [NSColor clearColor];
    self.panel.hasShadow = YES;
    self.panel.hidesOnDeactivate = NO;

    __weak typeof(self) weakSelf = self;
    self.panel.onEscape = ^{ [weakSelf closePanel]; };

    self.bgView = [[NSVisualEffectView alloc] initWithFrame:frame];
    self.bgView.material = NSVisualEffectMaterialPopover;
    self.bgView.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    self.bgView.state = NSVisualEffectStateActive;
    self.bgView.wantsLayer = YES;
    self.bgView.layer.cornerRadius = 12.0;
    self.bgView.layer.cornerCurve = @"continuous";
    self.bgView.layer.masksToBounds = YES;
    self.panel.contentView = self.bgView;

    // Grounding layer: keeps native blur at the edges but stops bright windows behind
    // from washing the popover to mid-gray (which is what made the red read as neon).
    SGCardView *ground = [[SGCardView alloc] initWithFrame:self.bgView.bounds];
    ground.wantsLayer = YES;
    ground.cardBg = SGGround();
    ground.cardBorder = SGPanelEdge();
    ground.borderWidth = 0.5;
    ground.cornerRadius = 12.0;
    ground.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    [self.bgView addSubview:ground];

    self.rootStack = [[NSStackView alloc] initWithFrame:NSZeroRect];
    self.rootStack.orientation = NSUserInterfaceLayoutOrientationVertical;
    self.rootStack.alignment = NSLayoutAttributeLeading;
    self.rootStack.spacing = 10;
    self.rootStack.translatesAutoresizingMaskIntoConstraints = NO;
    [self.bgView addSubview:self.rootStack];

    [NSLayoutConstraint activateConstraints:@[
        [self.rootStack.topAnchor constraintEqualToAnchor:self.bgView.topAnchor constant:14],
        [self.rootStack.leadingAnchor constraintEqualToAnchor:self.bgView.leadingAnchor constant:14],
        [self.rootStack.trailingAnchor constraintEqualToAnchor:self.bgView.trailingAnchor constant:-14],
        [self.rootStack.widthAnchor constraintEqualToConstant:336]
    ]];
}

// MARK: - Instant Panel Toggle

- (void)togglePanel:(id)sender {
    if (self.panel.isVisible) [self closePanel];
    else [self openPanel];
}

- (void)openPanel {
    NSStatusBarButton *btn = self.statusItem.button;
    if (!btn || !btn.window) return;

    [self rebuildUI];
    [self positionPanelBelowButton:btn];

    btn.highlighted = YES;
    [self.panel orderFrontRegardless];
    [self.panel makeKeyWindow];

    if (!self.globalClickMonitor) {
        __weak typeof(self) weakSelf = self;
        self.globalClickMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:(NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown) handler:^(NSEvent *e) {
            [weakSelf closePanel];
        }];
    }
    if (!self.localKeyMonitor) {
        __weak typeof(self) weakSelf = self;
        self.localKeyMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^NSEvent *(NSEvent *e) {
            if (e.keyCode == 53) {
                [weakSelf closePanel];
                return nil;
            }
            if ((e.modifierFlags & NSEventModifierFlagCommand) && [[e.charactersIgnoringModifiers lowercaseString] isEqualToString:@"r"]) {
                [weakSelf triggerRescan];
                return nil;
            }
            return e;
        }];
    }

    if (!self.lastFetchAt || -[self.lastFetchAt timeIntervalSinceNow] > 5.0) {
        [self refreshSnapshotForce:NO];
    }
}

- (void)closePanel {
    if (self.globalClickMonitor) {
        [NSEvent removeMonitor:self.globalClickMonitor];
        self.globalClickMonitor = nil;
    }
    if (self.localKeyMonitor) {
        [NSEvent removeMonitor:self.localKeyMonitor];
        self.localKeyMonitor = nil;
    }
    [self.panel orderOut:nil];
    self.statusItem.button.highlighted = NO;
}

- (void)positionPanelBelowButton:(NSStatusBarButton *)btn {
    [self.bgView layoutSubtreeIfNeeded];
    CGFloat contentH = self.rootStack.fittingSize.height + 28.0;
    if (contentH < 140) contentH = 140;
    if (contentH > 580) contentH = 580;

    NSRect btnWinFrame = btn.window.frame;
    NSScreen *screen = btn.window.screen ?: [NSScreen mainScreen];
    NSRect vis = screen.visibleFrame;

    CGFloat w = 364.0;
    CGFloat x = NSMidX(btnWinFrame) - w / 2.0;
    if (x + w > NSMaxX(vis) - 8.0) x = NSMaxX(vis) - w - 8.0;
    if (x < NSMinX(vis) + 8.0) x = NSMinX(vis) + 8.0;
    CGFloat y = NSMinY(btnWinFrame) - contentH - 4.0;

    [self.panel setFrame:NSMakeRect(round(x), round(y), w, round(contentH)) display:YES animate:NO];
    [self.panel invalidateShadow];
}

// MARK: - Status Icon (Outlined Drive)

- (void)updateStatusItem:(NSDictionary *)dict {
    NSStatusBarButton *btn = self.statusItem.button;
    if (!btn) return;
    NSString *state = dict[@"state"] ?: @"healthy";
    NSDictionary *disk = dict[@"disk"];
    NSString *availNum = disk[@"avail_number"] ?: @"--";
    NSString *availUnit = disk[@"avail_unit"] ?: @"GiB";
    NSString *sub = disk[@"subtitle"] ?: @"";

    btn.image = [self statusIconForState:state];
    btn.title = @"";
    btn.toolTip = [NSString stringWithFormat:@"SpaceGuard — %@ %@ free (%@)", availNum, availUnit, sub];
}

- (NSImage *)statusIconForState:(NSString *)state {
    BOOL isCrit = [state isEqualToString:@"critical"];
    BOOL isWarn = [state isEqualToString:@"warning"];

    NSImageSymbolConfiguration *sizeCfg = [NSImageSymbolConfiguration configurationWithPointSize:15.5
                                                                                          weight:isCrit ? NSFontWeightSemibold : NSFontWeightMedium];
    if (!isCrit && !isWarn) {
        NSImage *base = [[NSImage imageWithSystemSymbolName:@"internaldrive" accessibilityDescription:@"SpaceGuard"] imageWithSymbolConfiguration:sizeCfg];
        base.template = YES;
        return base;
    }
    if (isCrit) {
        NSColor *vividRed = [NSColor colorWithSRGBRed:1.0 green:0.33 blue:0.29 alpha:1.0];
        NSImageSymbolConfiguration *colorCfg = [NSImageSymbolConfiguration configurationWithHierarchicalColor:vividRed];
        NSImage *img = [[NSImage imageWithSystemSymbolName:@"internaldrive" accessibilityDescription:@"SpaceGuard Critical"]
                        imageWithSymbolConfiguration:[sizeCfg configurationByApplyingConfiguration:colorCfg]];
        img.template = NO;
        return img;
    }

    NSImageSymbolConfiguration *labelCfg = [NSImageSymbolConfiguration configurationWithHierarchicalColor:[NSColor labelColor]];
    NSImage *base = [[NSImage imageWithSystemSymbolName:@"internaldrive" accessibilityDescription:@"SpaceGuard Warning"]
                     imageWithSymbolConfiguration:[sizeCfg configurationByApplyingConfiguration:labelCfg]];
    if (!base) return nil;

    NSSize sz = NSMakeSize(22, 18);
    NSImage *img = [NSImage imageWithSize:sz flipped:NO drawingHandler:^BOOL(NSRect rect) {
        NSRect drawRect = NSMakeRect((rect.size.width - base.size.width) / 2.0,
                                     (rect.size.height - base.size.height) / 2.0,
                                     base.size.width, base.size.height);
        [base drawInRect:drawRect];
        [[NSColor systemOrangeColor] setFill];
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(rect.size.width - 6.0, rect.size.height - 6.5, 5.5, 5.5)] fill];
        return YES;
    }];
    img.template = NO;
    return img;
}

// MARK: - Popover UI Rendering

- (NSColor *)softRed {
    return SGRed();
}

- (NSColor *)stateColor:(NSString *)state {
    if ([state isEqualToString:@"critical"]) return SGRed();
    if ([state isEqualToString:@"warning"]) return SGOrange();
    return [NSColor secondaryLabelColor];
}

// Flexible spacer for horizontal stacks: hugs nothing, has a definite (tiny) height so it
// can never introduce ambiguous vertical size into a row.
- (NSView *)spacer {
    NSView *v = [[NSView alloc] initWithFrame:NSZeroRect];
    v.translatesAutoresizingMaskIntoConstraints = NO;
    [v setContentHuggingPriority:1 forOrientation:NSLayoutConstraintOrientationHorizontal];
    [v setContentCompressionResistancePriority:1 forOrientation:NSLayoutConstraintOrientationHorizontal];
    [v.heightAnchor constraintEqualToConstant:1].active = YES;
    return v;
}

- (NSTextField *)label:(NSString *)text size:(CGFloat)sz weight:(NSFontWeight)w color:(NSColor *)col mono:(BOOL)mono {
    NSTextField *tf = [NSTextField labelWithString:text ?: @""];
    tf.font = mono ? [NSFont monospacedSystemFontOfSize:sz weight:w]
                   : [NSFont monospacedDigitSystemFontOfSize:sz weight:w];
    tf.textColor = col ?: [NSColor labelColor];
    tf.lineBreakMode = NSLineBreakByTruncatingTail;
    tf.maximumNumberOfLines = 1;
    return tf;
}

- (SGPillButton *)pillButton:(NSString *)title target:(id)target action:(SEL)sel tagObj:(id)obj copied:(BOOL)copied danger:(BOOL)danger tooltip:(NSString *)tip {
    SGPillButton *b = [[SGPillButton alloc] initWithFrame:NSZeroRect];
    b.title = title;
    b.target = target;
    b.action = sel;
    b.isCopied = copied;
    b.isDangerFill = danger;
    if (tip) b.toolTip = tip;
    if (obj && [obj isKindOfClass:[NSString class]]) b.identifier = obj;
    return b;
}

- (void)rebuildUI {
    for (NSView *v in [self.rootStack.arrangedSubviews copy]) {
        [self.rootStack removeArrangedSubview:v];
        [v removeFromSuperview];
    }

    if (!self.snap) {
        [self.rootStack addArrangedSubview:[self label:@"Loading SpaceGuard…" size:12 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO]];
        if (self.panel.isVisible && self.statusItem.button) [self positionPanelBelowButton:self.statusItem.button];
        return;
    }

    if (self.showAll) [self buildAllFindingsView];
    else [self buildMainView];

    if (self.panel.isVisible && self.statusItem.button) {
        [self positionPanelBelowButton:self.statusItem.button];
    }
}

- (void)buildMainView {
    NSDictionary *s = self.snap;
    NSString *state = s[@"state"] ?: @"healthy";
    NSDictionary *disk = s[@"disk"] ?: @{};
    NSColor *stCol = [self stateColor:state];

    // 1. Header block
    NSStackView *headerBlock = [NSStackView stackViewWithViews:@[]];
    headerBlock.orientation = NSUserInterfaceLayoutOrientationVertical;
    headerBlock.alignment = NSLayoutAttributeLeading;
    headerBlock.spacing = 7;

    NSStackView *topRow = [NSStackView stackViewWithViews:@[]];
    topRow.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    topRow.alignment = NSLayoutAttributeTop;

    NSStackView *leftCol = [NSStackView stackViewWithViews:@[]];
    leftCol.orientation = NSUserInterfaceLayoutOrientationVertical;
    leftCol.alignment = NSLayoutAttributeLeading;
    leftCol.spacing = 2;

    NSStackView *numRow = [NSStackView stackViewWithViews:@[
        [self label:(disk[@"avail_number"] ?: @"--") size:28 weight:NSFontWeightSemibold color:([state isEqualToString:@"critical"] ? [self softRed] : [NSColor labelColor]) mono:NO],
        [self label:[NSString stringWithFormat:@"%@ free", disk[@"avail_unit"] ?: @"GiB"] size:13 weight:NSFontWeightMedium color:[NSColor secondaryLabelColor] mono:NO]
    ]];
    numRow.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    numRow.alignment = NSLayoutAttributeFirstBaseline;
    numRow.spacing = 5;
    [leftCol addArrangedSubview:numRow];
    [leftCol addArrangedSubview:[self label:(disk[@"subtitle"] ?: @"") size:12 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO]];

    NSStackView *sparkCol = [NSStackView stackViewWithViews:@[]];
    sparkCol.orientation = NSUserInterfaceLayoutOrientationVertical;
    sparkCol.alignment = NSLayoutAttributeTrailing;
    sparkCol.spacing = 2;

    SGSparklineView *spark = [[SGSparklineView alloc] initWithFrame:NSMakeRect(0, 0, 86, 26)];
    spark.translatesAutoresizingMaskIntoConstraints = NO;
    [spark.widthAnchor constraintEqualToConstant:86].active = YES;
    [spark.heightAnchor constraintEqualToConstant:26].active = YES;
    id rawPts = s[@"sparkline"];
    if ([rawPts isKindOfClass:[NSArray class]]) spark.points = rawPts;
    spark.strokeColor = stCol;
    [sparkCol addArrangedSubview:spark];
    [sparkCol addArrangedSubview:[self label:@"24h" size:9.5 weight:NSFontWeightRegular color:[NSColor tertiaryLabelColor] mono:NO]];

    [topRow addArrangedSubview:leftCol];
    [topRow addArrangedSubview:[self spacer]];
    [topRow addArrangedSubview:sparkCol];
    [headerBlock addArrangedSubview:topRow];
    [topRow.widthAnchor constraintEqualToAnchor:headerBlock.widthAnchor].active = YES;

    SGCapacityBarView *bar = [[SGCapacityBarView alloc] initWithFrame:NSMakeRect(0, 0, 336, 4)];
    bar.translatesAutoresizingMaskIntoConstraints = NO;
    [bar.heightAnchor constraintEqualToConstant:4].active = YES;
    bar.usedFraction = [disk[@"used_pct"] doubleValue] / 100.0;
    bar.fillColor = [state isEqualToString:@"healthy"] ? [NSColor secondaryLabelColor] : stCol;
    [headerBlock addArrangedSubview:bar];
    [headerBlock setCustomSpacing:10 afterView:topRow];
    [bar.widthAnchor constraintEqualToAnchor:headerBlock.widthAnchor].active = YES;

    NSStackView *trendRow = [NSStackView stackViewWithViews:@[
        [self label:(s[@"delta_24h_label"] ?: @"") size:11.5 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO],
        [self spacer],
        [self label:(s[@"runway_label"] ?: @"") size:11.5 weight:([state isEqualToString:@"healthy"] ? NSFontWeightRegular : NSFontWeightMedium) color:([state isEqualToString:@"healthy"] ? [NSColor secondaryLabelColor] : stCol) mono:NO]
    ]];
    trendRow.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    [headerBlock addArrangedSubview:trendRow];
    [trendRow.widthAnchor constraintEqualToAnchor:headerBlock.widthAnchor].active = YES;

    [self.rootStack addArrangedSubview:headerBlock];
    [headerBlock.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;
    [self.rootStack setCustomSpacing:12 afterView:headerBlock];

    // Optional status toast
    if (self.bannerText.length > 0) {
        SGCardView *bc = [self makeCardWithBg:SGCardFill()];
        NSStackView *bs = [self horizontalStackInCard:bc vPad:6 hPad:9];
        [bs addArrangedSubview:[self label:(self.bannerBusy ? @"◌" : @"✓") size:11 weight:NSFontWeightSemibold color:(self.bannerBusy ? [NSColor secondaryLabelColor] : SGGreen()) mono:NO]];
        [bs addArrangedSubview:[self label:self.bannerText size:11 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO]];
        [self.rootStack addArrangedSubview:bc];
        [bc.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;
    }

    // 2. Spike banner (<30 min)
    NSDictionary *spike = [s[@"spike"] isKindOfClass:[NSDictionary class]] ? s[@"spike"] : nil;
    if (spike) {
        SGCardView *sc = [self makeCardWithBg:SGOrangeFill()];
        NSStackView *sr = [self horizontalStackInCard:sc vPad:10 hPad:10];
        NSStackView *st = [NSStackView stackViewWithViews:@[
            [self label:(spike[@"title"] ?: @"") size:12.5 weight:NSFontWeightSemibold color:[NSColor labelColor] mono:NO],
            [self label:(spike[@"detail"] ?: @"") size:11 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO]
        ]];
        st.orientation = NSUserInterfaceLayoutOrientationVertical;
        st.alignment = NSLayoutAttributeLeading;
        st.spacing = 1;
        BOOL spCopied = [self.copiedKey isEqualToString:@"__spike__"];
        SGPillButton *spBtn = [self pillButton:(spCopied ? @"✓ Copied" : @"Copy Prompt") target:self action:@selector(copySpikePrompt:) tagObj:nil copied:spCopied danger:NO tooltip:@"Copy a spike investigation prompt for your agent"];
        [sr addArrangedSubview:st];
        [sr addArrangedSubview:[self spacer]];
        [sr addArrangedSubview:spBtn];
        [self.rootStack addArrangedSubview:sc];
        [sc.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;
    }

    // Critical banner
    if ([state isEqualToString:@"critical"]) {
        SGCardView *cc = [self makeCardWithBg:SGRedFill()];
        NSStackView *cs = [self verticalStackInCard:cc spacing:8 vPad:10 hPad:10];
        [cs addArrangedSubview:[self label:@"Disk nearly full" size:12.5 weight:NSFontWeightSemibold color:[self softRed] mono:NO]];
        NSStackView *br = [NSStackView stackViewWithViews:@[]];
        br.orientation = NSUserInterfaceLayoutOrientationHorizontal;
        br.spacing = 6;
        NSDictionary *bal = [s[@"ballast"] isKindOfClass:[NSDictionary class]] ? s[@"ballast"] : nil;
        if ([bal[@"exists"] boolValue]) {
            if (self.confirmBallast) {
                [br addArrangedSubview:[self pillButton:[NSString stringWithFormat:@"Confirm release %@", bal[@"size_label"] ?: @"15 GiB"] target:self action:@selector(doConfirmBallast:) tagObj:nil copied:NO danger:YES tooltip:nil]];
                [br addArrangedSubview:[self pillButton:@"Cancel" target:self action:@selector(doCancelBallast:) tagObj:nil copied:NO danger:NO tooltip:nil]];
            } else {
                [br addArrangedSubview:[self pillButton:[NSString stringWithFormat:@"Release %@ Ballast", bal[@"size_label"] ?: @"15 GiB"] target:self action:@selector(doAskBallast:) tagObj:nil copied:NO danger:YES tooltip:@"Delete the emergency ballast file to instantly free space"]];
            }
        }
        SGPillButton *lossBtn = [self pillButton:[NSString stringWithFormat:@"Lossless pass · %@", s[@"lossless_est_label"] ?: @"--"] target:self action:@selector(doLosslessPass:) tagObj:nil copied:NO danger:NO tooltip:@"Run dedupe, transparent compression, idle freeze-dry & cold compost (zero user data lost)"];
        lossBtn.enabled = !self.busy;
        [br addArrangedSubview:lossBtn];
        [cs addArrangedSubview:br];
        [self.rootStack addArrangedSubview:cc];
        [cc.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;
    }

    // 3. Last receipt OR Overnight off card
    NSDictionary *rec = [s[@"last_receipt"] isKindOfClass:[NSDictionary class]] ? s[@"last_receipt"] : nil;
    if (rec) {
        SGCardView *rc = [self makeCardWithBg:SGCardFill()];
        NSStackView *rs = [self verticalStackInCard:rc spacing:6 vPad:10 hPad:10];

        NSStackView *hr = [NSStackView stackViewWithViews:@[]];
        hr.orientation = NSUserInterfaceLayoutOrientationHorizontal;
        hr.alignment = NSLayoutAttributeCenterY;
        hr.spacing = 9;

        NSView *ico = [self symbolBadge:@"checkmark" tint:SGGreen() bg:SGGreenFill()];
        NSStackView *txt = [NSStackView stackViewWithViews:@[
            [self label:(rec[@"headline"] ?: @"") size:12.5 weight:NSFontWeightMedium color:[NSColor labelColor] mono:NO],
            [self label:(rec[@"subtitle"] ?: @"") size:11 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO]
        ]];
        txt.orientation = NSUserInterfaceLayoutOrientationVertical;
        txt.alignment = NSLayoutAttributeLeading;
        txt.spacing = 1;
        [hr addArrangedSubview:ico];
        [hr addArrangedSubview:txt];
        [hr addArrangedSubview:[self spacer]];
        [hr addArrangedSubview:[self label:(self.expandReceipt ? @"⌄" : @"›") size:12 weight:NSFontWeightRegular color:[NSColor tertiaryLabelColor] mono:NO]];
        [hr addGestureRecognizer:[[NSClickGestureRecognizer alloc] initWithTarget:self action:@selector(toggleReceipt:)]];

        [rs addArrangedSubview:hr];
        [hr.widthAnchor constraintEqualToAnchor:rs.widthAnchor].active = YES;

        if (self.expandReceipt && [rec[@"breakdown"] isKindOfClass:[NSDictionary class]]) {
            NSDictionary *bd = rec[@"breakdown"];
            [self addDividerTo:rs];
            [rs addArrangedSubview:[self kvRow:@"APFS CoW dedupe" value:bd[@"dedupe_label"]]];
            [rs addArrangedSubview:[self kvRow:@"Transparent compress" value:bd[@"compress_label"]]];
            [rs addArrangedSubview:[self kvRow:@"Worktree freeze-dry" value:bd[@"freeze_dry_label"]]];
            [rs addArrangedSubview:[self kvRow:@"zstd Compost" value:bd[@"compost_label"]]];
        }
        [self.rootStack addArrangedSubview:rc];
        [rc.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;
    } else if (![s[@"nightly_installed"] boolValue]) {
        SGCardView *nc = [self makeCardWithBg:SGCardFill()];
        NSStackView *nr = [self horizontalStackInCard:nc vPad:10 hPad:10];
        NSTextField *subL = [self label:@"Lossless dedupe, compress, freeze-dry & compost at 03:15" size:11 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO];
        subL.maximumNumberOfLines = 2;
        subL.lineBreakMode = NSLineBreakByWordWrapping;
        subL.cell.wraps = YES;
        subL.preferredMaxLayoutWidth = 228;

        NSStackView *nt = [NSStackView stackViewWithViews:@[
            [self label:@"Overnight protection is off" size:12.5 weight:NSFontWeightSemibold color:[NSColor labelColor] mono:NO],
            subL
        ]];
        nt.orientation = NSUserInterfaceLayoutOrientationVertical;
        nt.alignment = NSLayoutAttributeLeading;
        nt.spacing = 3;
        SGPillButton *onBtn = [self pillButton:@"Turn On" target:self action:@selector(doEnableNightly:) tagObj:nil copied:NO danger:NO tooltip:@"Install the 03:15 launchd job for the 4 lossless operations"];
        onBtn.enabled = !self.busy;
        [nr addArrangedSubview:nt];
        [nr addArrangedSubview:[self spacer]];
        [nr addArrangedSubview:onBtn];
        [self.rootStack addArrangedSubview:nc];
        [nc.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;
    }

    // 4. Needs your call (compact top-3 list)
    NSStackView *needsBlock = [NSStackView stackViewWithViews:@[]];
    needsBlock.orientation = NSUserInterfaceLayoutOrientationVertical;
    needsBlock.alignment = NSLayoutAttributeLeading;
    needsBlock.spacing = 4;

    NSStackView *secHead = [NSStackView stackViewWithViews:@[
        [self label:@"Needs your call" size:12 weight:NSFontWeightSemibold color:[NSColor secondaryLabelColor] mono:NO],
        [self spacer],
        [self label:([s[@"has_scan"] boolValue] ? (s[@"reviewable_est_label"] ?: @"") : @"") size:11 weight:NSFontWeightRegular color:[NSColor tertiaryLabelColor] mono:NO]
    ]];
    secHead.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    secHead.alignment = NSLayoutAttributeFirstBaseline;
    [needsBlock addArrangedSubview:secHead];
    [secHead.widthAnchor constraintEqualToAnchor:needsBlock.widthAnchor].active = YES;

    NSArray *top = [s[@"top_items"] isKindOfClass:[NSArray class]] ? s[@"top_items"] : @[];
    if (![s[@"has_scan"] boolValue]) {
        NSStackView *emptyR = [NSStackView stackViewWithViews:@[
            [self label:@"No scan saved yet." size:12 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO],
            [self spacer],
            [self pillButton:@"Scan Now" target:self action:@selector(doRescan:) tagObj:nil copied:NO danger:NO tooltip:nil]
        ]];
        emptyR.orientation = NSUserInterfaceLayoutOrientationHorizontal;
        [needsBlock addArrangedSubview:emptyR];
        [emptyR.widthAnchor constraintEqualToAnchor:needsBlock.widthAnchor].active = YES;
    } else if (top.count == 0) {
        [needsBlock addArrangedSubview:[self label:@"✓ Nothing needs you right now." size:12 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO]];
    } else {
        // Compact list container (2pt row spacing)
        NSStackView *rowsStack = [NSStackView stackViewWithViews:@[]];
        rowsStack.orientation = NSUserInterfaceLayoutOrientationVertical;
        rowsStack.alignment = NSLayoutAttributeLeading;
        rowsStack.spacing = 2;
        for (NSDictionary *item in top) {
            NSView *iv = [self buildItemView:item dimmed:NO];
            [rowsStack addArrangedSubview:iv];
            [iv.widthAnchor constraintEqualToAnchor:rowsStack.widthAnchor].active = YES;
        }
        [needsBlock addArrangedSubview:rowsStack];
        [rowsStack.widthAnchor constraintEqualToAnchor:needsBlock.widthAnchor].active = YES;

        NSInteger totalAll = [s[@"total_all_count"] integerValue];
        if (totalAll > (NSInteger)top.count) {
            NSStackView *moreRow = [NSStackView stackViewWithViews:@[
                [self label:[NSString stringWithFormat:@"Show all %ld", (long)totalAll] size:12 weight:NSFontWeightMedium color:[NSColor secondaryLabelColor] mono:NO],
                [self spacer],
                [self label:@"›" size:13 weight:NSFontWeightRegular color:[NSColor tertiaryLabelColor] mono:NO]
            ]];
            moreRow.orientation = NSUserInterfaceLayoutOrientationHorizontal;
            moreRow.edgeInsets = NSEdgeInsetsMake(4, 7, 0, 7);
            [moreRow addGestureRecognizer:[[NSClickGestureRecognizer alloc] initWithTarget:self action:@selector(openAllFindings:)]];
            [needsBlock addArrangedSubview:moreRow];
            [moreRow.widthAnchor constraintEqualToAnchor:needsBlock.widthAnchor].active = YES;
        }
    }

    [self.rootStack addArrangedSubview:needsBlock];
    [needsBlock.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;

    // 5. Divider + Footer
    [self addDividerTo:self.rootStack];

    BOOL auditCopied = [self.copiedKey isEqualToString:@"__audit__"];
    SGPillButton *auditBtn = [self pillButton:(auditCopied ? @"✓ Copied — paste in chat" : @"Copy Audit Prompt")
                                       target:self action:@selector(copyAuditPrompt:) tagObj:nil
                                       copied:auditCopied danger:NO
                                      tooltip:@"Copy a full-disk audit prompt to paste into Claude Code, Codex, or T3 Code"];

    NSButton *refreshBtn = [NSButton buttonWithImage:[NSImage imageWithSystemSymbolName:@"arrow.clockwise" accessibilityDescription:@"Rescan"] target:self action:@selector(doRescan:)];
    refreshBtn.bordered = NO;
    refreshBtn.contentTintColor = [NSColor secondaryLabelColor];
    refreshBtn.toolTip = @"Rescan SSD now (⌘R)";
    refreshBtn.enabled = !self.busy;

    NSButton *menuBtn = [NSButton buttonWithImage:[NSImage imageWithSystemSymbolName:@"ellipsis" accessibilityDescription:@"More"] target:self action:@selector(showMoreMenu:)];
    menuBtn.bordered = NO;
    menuBtn.contentTintColor = [NSColor secondaryLabelColor];
    menuBtn.toolTip = @"More actions";

    NSStackView *footer = [NSStackView stackViewWithViews:@[
        auditBtn,
        [self spacer],
        [self label:(s[@"scanned_ago_label"] ?: @"") size:11 weight:NSFontWeightRegular color:[NSColor tertiaryLabelColor] mono:NO],
        refreshBtn,
        menuBtn
    ]];
    footer.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    footer.alignment = NSLayoutAttributeCenterY;
    footer.spacing = 8;
    [self.rootStack addArrangedSubview:footer];
    [footer.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;
}

- (void)buildAllFindingsView {
    NSDictionary *s = self.snap;
    SGPillButton *backBtn = [self pillButton:@"‹ Back" target:self action:@selector(goBack:) tagObj:nil copied:NO danger:NO tooltip:nil];
    NSStackView *hdr = [NSStackView stackViewWithViews:@[
        backBtn,
        [self spacer],
        [self label:[NSString stringWithFormat:@"All findings (%ld)", (long)[s[@"total_all_count"] integerValue]] size:12 weight:NSFontWeightSemibold color:[NSColor labelColor] mono:NO],
        [self spacer]
    ]];
    hdr.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    [self.rootStack addArrangedSubview:hdr];
    [hdr.widthAnchor constraintEqualToAnchor:self.rootStack.widthAnchor].active = YES;
    [self addDividerTo:self.rootStack];

    NSScrollView *scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 336, 400)];
    scroll.drawsBackground = NO;
    scroll.hasVerticalScroller = YES;
    scroll.autohidesScrollers = YES;
    scroll.translatesAutoresizingMaskIntoConstraints = NO;
    [scroll.widthAnchor constraintEqualToConstant:336].active = YES;
    [scroll.heightAnchor constraintEqualToConstant:400].active = YES;

    SGFlippedView *doc = [[SGFlippedView alloc] initWithFrame:NSMakeRect(0, 0, 330, 400)];
    NSStackView *list = [NSStackView stackViewWithViews:@[]];
    list.orientation = NSUserInterfaceLayoutOrientationVertical;
    list.alignment = NSLayoutAttributeLeading;
    list.spacing = 3;
    list.translatesAutoresizingMaskIntoConstraints = NO;
    [doc addSubview:list];
    [NSLayoutConstraint activateConstraints:@[
        [list.topAnchor constraintEqualToAnchor:doc.topAnchor constant:2],
        [list.leadingAnchor constraintEqualToAnchor:doc.leadingAnchor],
        [list.trailingAnchor constraintEqualToAnchor:doc.trailingAnchor constant:-6],
        [list.widthAnchor constraintEqualToConstant:324]
    ]];

    NSArray *rev = [s[@"all_review"] isKindOfClass:[NSArray class]] ? s[@"all_review"] : @[];
    NSArray *dm = [s[@"all_dark_matter"] isKindOfClass:[NSArray class]] ? s[@"all_dark_matter"] : @[];
    NSArray *loss = [s[@"all_lossless"] isKindOfClass:[NSArray class]] ? s[@"all_lossless"] : @[];

    if (rev.count > 0) {
        [list addArrangedSubview:[self sectionTitle:@"Needs review" count:rev.count color:[NSColor secondaryLabelColor] tooltip:nil]];
        for (NSDictionary *it in rev) {
            NSView *v = [self buildItemView:it dimmed:NO];
            [list addArrangedSubview:v];
            [v.widthAnchor constraintEqualToAnchor:list.widthAnchor].active = YES;
        }
    }
    if (dm.count > 0) {
        [list addArrangedSubview:[self sectionTitle:@"Dark matter ⓘ" count:dm.count color:SGPurple() tooltip:kDarkMatterExplain]];
        for (NSDictionary *it in dm) {
            NSView *v = [self buildItemView:it dimmed:NO];
            [list addArrangedSubview:v];
            [v.widthAnchor constraintEqualToAnchor:list.widthAnchor].active = YES;
        }
    }
    if (loss.count > 0) {
        [list addArrangedSubview:[self sectionTitle:@"Handled by lossless pass" count:loss.count color:SGGreen() tooltip:nil]];
        for (NSDictionary *it in loss) {
            NSView *v = [self buildItemView:it dimmed:YES];
            [list addArrangedSubview:v];
            [v.widthAnchor constraintEqualToAnchor:list.widthAnchor].active = YES;
        }
    }

    [doc layoutSubtreeIfNeeded];
    CGFloat lh = MAX(400, list.fittingSize.height + 12);
    doc.frame = NSMakeRect(0, 0, 330, lh);
    scroll.documentView = doc;
    [self.rootStack addArrangedSubview:scroll];
}

- (NSView *)sectionTitle:(NSString *)t count:(NSUInteger)c color:(NSColor *)col tooltip:(NSString *)tip {
    NSTextField *lbl = [self label:[NSString stringWithFormat:@"%@  %lu", t, (unsigned long)c] size:11 weight:NSFontWeightSemibold color:col mono:NO];
    if (tip) lbl.toolTip = tip;
    return lbl;
}

// Compact item row
- (NSView *)buildItemView:(NSDictionary *)item dimmed:(BOOL)dimmed {
    NSString *iid = item[@"id"] ?: @"";
    BOOL isOpen = [self.expandedItemID isEqualToString:iid];
    BOOL isDM = [item[@"is_dark_matter"] boolValue];

    SGCardView *card = [self makeCardWithBg:(isOpen ? SGRowOpen() : [NSColor clearColor])];
    card.cornerRadius = 7.0;
    card.alphaValue = dimmed ? 0.65 : 1.0;

    NSStackView *box = [self verticalStackInCard:card spacing:6 vPad:6 hPad:7];

    NSStackView *top = [NSStackView stackViewWithViews:@[]];
    top.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    top.alignment = NSLayoutAttributeCenterY;
    top.spacing = 9;

    NSView *ico = [self symbolBadge:(item[@"icon"] ?: @"doc")
                               tint:(isDM ? SGPurple() : [NSColor secondaryLabelColor])
                                 bg:(isDM ? SGPurpleFill() : SGBadgeFill())];

    NSStackView *mid = [NSStackView stackViewWithViews:@[]];
    mid.orientation = NSUserInterfaceLayoutOrientationVertical;
    mid.alignment = NSLayoutAttributeLeading;
    mid.spacing = 1;

    NSStackView *titleRow = [NSStackView stackViewWithViews:@[]];
    titleRow.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    titleRow.alignment = NSLayoutAttributeCenterY;
    titleRow.spacing = 5;

    NSTextField *tLbl = [self label:(item[@"title"] ?: @"") size:12.5 weight:NSFontWeightMedium color:[NSColor labelColor] mono:NO];
    tLbl.lineBreakMode = NSLineBreakByTruncatingTail;
    [tLbl setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    [titleRow addArrangedSubview:tLbl];

    if (isDM) {
        SGCardView *pill = [self makeCardWithBg:SGPurpleFill()];
        pill.cornerRadius = 3.0;
        pill.toolTip = kDarkMatterExplain;
        NSTextField *pl = [self label:@"DARK MATTER" size:9 weight:NSFontWeightBold color:SGPurple() mono:NO];
        pl.toolTip = kDarkMatterExplain;
        pl.translatesAutoresizingMaskIntoConstraints = NO;
        [pill addSubview:pl];
        [NSLayoutConstraint activateConstraints:@[
            [pl.topAnchor constraintEqualToAnchor:pill.topAnchor constant:1.5],
            [pl.bottomAnchor constraintEqualToAnchor:pill.bottomAnchor constant:-1.5],
            [pl.leadingAnchor constraintEqualToAnchor:pill.leadingAnchor constant:4],
            [pl.trailingAnchor constraintEqualToAnchor:pill.trailingAnchor constant:-4]
        ]];
        [titleRow addArrangedSubview:pill];
    }

    NSTextField *subLbl = [self label:(item[@"subtitle"] ?: @"") size:11 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO];
    [subLbl setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    [mid addArrangedSubview:titleRow];
    [mid addArrangedSubview:subLbl];

    NSTextField *szLbl = [self label:(item[@"size_label"] ?: @"") size:12 weight:NSFontWeightMedium color:[NSColor secondaryLabelColor] mono:NO];
    [szLbl setContentHuggingPriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];
    [szLbl setContentCompressionResistancePriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];

    [top addArrangedSubview:ico];
    [top addArrangedSubview:mid];
    [top addArrangedSubview:szLbl];

    top.identifier = iid;
    [top addGestureRecognizer:[[NSClickGestureRecognizer alloc] initWithTarget:self action:@selector(toggleItemClick:)]];
    [box addArrangedSubview:top];
    [top.widthAnchor constraintEqualToAnchor:box.widthAnchor].active = YES;

    if (isOpen) {
        NSStackView *det = [NSStackView stackViewWithViews:@[]];
        det.orientation = NSUserInterfaceLayoutOrientationVertical;
        det.alignment = NSLayoutAttributeLeading;
        det.spacing = 5;
        det.edgeInsets = NSEdgeInsetsMake(2, 33, 2, 0);

        NSTextField *pathLbl = [self label:(item[@"path"] ?: @"") size:10 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:YES];
        pathLbl.lineBreakMode = NSLineBreakByTruncatingMiddle;
        pathLbl.selectable = YES;
        [det addArrangedSubview:pathLbl];

        if (isDM) {
            NSTextField *dmHelp = [self label:kDarkMatterExplain size:10.5 weight:NSFontWeightRegular color:SGPurple() mono:NO];
            dmHelp.maximumNumberOfLines = 3;
            dmHelp.lineBreakMode = NSLineBreakByWordWrapping;
            dmHelp.preferredMaxLayoutWidth = 285;
            [det addArrangedSubview:dmHelp];
        }

        NSString *birth = item[@"birth_cert_label"];
        if (birth.length > 0) {
            [det addArrangedSubview:[self label:[@"Origin: " stringByAppendingString:birth] size:10 weight:NSFontWeightRegular color:[NSColor tertiaryLabelColor] mono:NO]];
        }

        BOOL isCopied = [self.copiedKey isEqualToString:iid];
        SGPillButton *cpBtn = [self pillButton:(isCopied ? @"✓ Copied! Paste in chat" : @"Copy Item Prompt")
                                        target:self action:@selector(copyItemPromptClick:) tagObj:iid
                                        copied:isCopied danger:NO
                                       tooltip:@"Copy a focused prompt for this item to paste into your coding agent"];
        SGPillButton *revBtn = [self pillButton:@"Reveal in Finder"
                                         target:self action:@selector(revealPathClick:) tagObj:(item[@"path"] ?: @"")
                                         copied:NO danger:NO
                                        tooltip:@"Open this folder in Finder"];

        NSStackView *btns = [NSStackView stackViewWithViews:@[cpBtn, revBtn]];
        btns.orientation = NSUserInterfaceLayoutOrientationHorizontal;
        btns.spacing = 6;
        [det addArrangedSubview:btns];
        [box addArrangedSubview:det];
        [det.widthAnchor constraintEqualToAnchor:box.widthAnchor].active = YES;
    }
    return card;
}

- (NSView *)symbolBadge:(NSString *)symName tint:(NSColor *)tint bg:(NSColor *)bg {
    SGCardView *wrap = [self makeCardWithBg:bg];
    wrap.cornerRadius = 6.0;
    wrap.translatesAutoresizingMaskIntoConstraints = NO;
    [wrap.widthAnchor constraintEqualToConstant:24].active = YES;
    [wrap.heightAnchor constraintEqualToConstant:24].active = YES;

    NSImageSymbolConfiguration *cfg = [NSImageSymbolConfiguration configurationWithPointSize:11.5 weight:NSFontWeightMedium];
    NSImage *img = [[NSImage imageWithSystemSymbolName:symName accessibilityDescription:nil] imageWithSymbolConfiguration:cfg];
    NSImageView *iv = [NSImageView imageViewWithImage:img ?: [[NSImage alloc] init]];
    iv.contentTintColor = tint;
    iv.translatesAutoresizingMaskIntoConstraints = NO;
    [wrap addSubview:iv];
    [NSLayoutConstraint activateConstraints:@[
        [iv.centerXAnchor constraintEqualToAnchor:wrap.centerXAnchor],
        [iv.centerYAnchor constraintEqualToAnchor:wrap.centerYAnchor]
    ]];
    return wrap;
}

- (SGCardView *)makeCardWithBg:(NSColor *)bg {
    SGCardView *c = [[SGCardView alloc] initWithFrame:NSZeroRect];
    c.wantsLayer = YES;
    c.cardBg = bg;
    c.translatesAutoresizingMaskIntoConstraints = NO;
    return c;
}

- (NSStackView *)verticalStackInCard:(NSView *)card spacing:(CGFloat)sp vPad:(CGFloat)vp hPad:(CGFloat)hp {
    NSStackView *s = [NSStackView stackViewWithViews:@[]];
    s.orientation = NSUserInterfaceLayoutOrientationVertical;
    s.alignment = NSLayoutAttributeLeading;
    s.spacing = sp;
    s.translatesAutoresizingMaskIntoConstraints = NO;
    [card addSubview:s];
    [NSLayoutConstraint activateConstraints:@[
        [s.topAnchor constraintEqualToAnchor:card.topAnchor constant:vp],
        [s.bottomAnchor constraintEqualToAnchor:card.bottomAnchor constant:-vp],
        [s.leadingAnchor constraintEqualToAnchor:card.leadingAnchor constant:hp],
        [s.trailingAnchor constraintEqualToAnchor:card.trailingAnchor constant:-hp]
    ]];
    return s;
}

- (NSStackView *)horizontalStackInCard:(NSView *)card vPad:(CGFloat)vp hPad:(CGFloat)hp {
    NSStackView *s = [NSStackView stackViewWithViews:@[]];
    s.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    s.alignment = NSLayoutAttributeCenterY;
    s.spacing = 8;
    s.translatesAutoresizingMaskIntoConstraints = NO;
    [card addSubview:s];
    [NSLayoutConstraint activateConstraints:@[
        [s.topAnchor constraintEqualToAnchor:card.topAnchor constant:vp],
        [s.bottomAnchor constraintEqualToAnchor:card.bottomAnchor constant:-vp],
        [s.leadingAnchor constraintEqualToAnchor:card.leadingAnchor constant:hp],
        [s.trailingAnchor constraintEqualToAnchor:card.trailingAnchor constant:-hp]
    ]];
    return s;
}

// 1pt adaptive hairline that stretches to its stack's width (no fixed 336pt that fights card padding).
- (void)addDividerTo:(NSStackView *)stack {
    SGCardView *div = [self makeCardWithBg:SGDyn(SGRGB(0, 0, 0, 0.09), SGRGB(1, 1, 1, 0.09))];
    div.cornerRadius = 0.5;
    [div.heightAnchor constraintEqualToConstant:1].active = YES;
    [stack addArrangedSubview:div];
    [div.widthAnchor constraintEqualToAnchor:stack.widthAnchor].active = YES;
}

- (NSView *)kvRow:(NSString *)k value:(NSString *)v {
    NSStackView *r = [NSStackView stackViewWithViews:@[
        [self label:k size:10.5 weight:NSFontWeightRegular color:[NSColor secondaryLabelColor] mono:NO],
        [self spacer],
        [self label:(v ?: @"") size:10.5 weight:NSFontWeightRegular color:[NSColor labelColor] mono:NO]
    ]];
    r.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    r.edgeInsets = NSEdgeInsetsMake(0, 32, 0, 0);
    return r;
}

// MARK: - Actions

- (void)toggleReceipt:(id)sender { self.expandReceipt = !self.expandReceipt; [self rebuildUI]; }
- (void)openAllFindings:(id)sender { self.showAll = YES; [self rebuildUI]; }
- (void)goBack:(id)sender { self.showAll = NO; [self rebuildUI]; }

- (void)toggleItemClick:(NSClickGestureRecognizer *)gr {
    NSString *iid = gr.view.identifier;
    if (!iid) return;
    self.expandedItemID = [self.expandedItemID isEqualToString:iid] ? nil : iid;
    [self rebuildUI];
}

- (NSDictionary *)findItemByID:(NSString *)iid {
    for (NSString *k in @[@"top_items", @"all_review", @"all_dark_matter", @"all_lossless"]) {
        NSArray *arr = [self.snap[k] isKindOfClass:[NSArray class]] ? self.snap[k] : nil;
        for (NSDictionary *it in arr) {
            if ([it[@"id"] isEqualToString:iid]) return it;
        }
    }
    return nil;
}

- (void)copyText:(NSString *)text flashKey:(NSString *)key {
    if (!text) return;
    NSPasteboard *pb = [NSPasteboard generalPasteboard];
    [pb clearContents];
    [pb setString:text forType:NSPasteboardTypeString];
    self.copiedKey = key;
    [self rebuildUI];
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(2.0 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
        if ([self.copiedKey isEqualToString:key]) {
            self.copiedKey = nil;
            [self rebuildUI];
        }
    });
}

- (void)copyItemPromptClick:(NSButton *)sender {
    NSDictionary *it = [self findItemByID:sender.identifier];
    if (it) [self copyText:it[@"prompt"] flashKey:sender.identifier];
}

- (void)copyAuditPrompt:(id)sender { [self copyText:self.snap[@"audit_prompt"] flashKey:@"__audit__"]; }

- (void)copySpikePrompt:(id)sender {
    NSDictionary *spike = self.snap[@"spike"];
    if ([spike isKindOfClass:[NSDictionary class]]) [self copyText:spike[@"prompt"] flashKey:@"__spike__"];
}

- (void)revealPathClick:(NSButton *)sender {
    NSString *p = sender.identifier;
    if (p.length > 0) {
        [[NSWorkspace sharedWorkspace] activateFileViewerSelectingURLs:@[[NSURL fileURLWithPath:p]]];
        [self closePanel];
    }
}

- (void)doRescan:(id)sender { [self triggerRescan]; }
- (void)doLosslessPass:(id)sender { [self triggerLosslessPass]; }
- (void)doEnableNightly:(id)sender { [self triggerToggleNightly:YES]; }
- (void)doAskBallast:(id)sender { self.confirmBallast = YES; [self rebuildUI]; }
- (void)doCancelBallast:(id)sender { self.confirmBallast = NO; [self rebuildUI]; }
- (void)doConfirmBallast:(id)sender { self.confirmBallast = NO; [self triggerReleaseBallast]; }

- (void)showMoreMenu:(NSButton *)sender {
    NSMenu *menu = [[NSMenu alloc] initWithTitle:@"SpaceGuard"];
    BOOL nightlyOn = [self.snap[@"nightly_installed"] boolValue];
    NSDictionary *bal = [self.snap[@"ballast"] isKindOfClass:[NSDictionary class]] ? self.snap[@"ballast"] : nil;

    NSMenuItem *i1 = [[NSMenuItem alloc] initWithTitle:@"Run Lossless Pass Now" action:@selector(doLosslessPass:) keyEquivalent:@""];
    i1.target = self;
    [menu addItem:i1];

    NSMenuItem *i2 = [[NSMenuItem alloc] initWithTitle:@"Rescan SSD" action:@selector(doRescan:) keyEquivalent:@"r"];
    i2.target = self;
    [menu addItem:i2];

    if ([bal[@"exists"] boolValue]) {
        NSMenuItem *ib = [[NSMenuItem alloc] initWithTitle:[NSString stringWithFormat:@"Release %@ Ballast…", bal[@"size_label"] ?: @"15 GiB"] action:@selector(doAskBallast:) keyEquivalent:@""];
        ib.target = self;
        [menu addItem:ib];
    }

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *iNight = [[NSMenuItem alloc] initWithTitle:@"Overnight Protection (03:15)" action:@selector(menuToggleNightly:) keyEquivalent:@""];
    iNight.target = self;
    iNight.state = nightlyOn ? NSControlStateValueOn : NSControlStateValueOff;
    [menu addItem:iNight];

    NSMenuItem *iRec = [[NSMenuItem alloc] initWithTitle:@"Open Receipts (runs.jsonl)" action:@selector(menuOpenReceipts:) keyEquivalent:@""];
    iRec.target = self;
    [menu addItem:iRec];

    NSMenuItem *iCfg = [[NSMenuItem alloc] initWithTitle:@"Open Config (config.json)" action:@selector(menuOpenConfig:) keyEquivalent:@""];
    iCfg.target = self;
    [menu addItem:iCfg];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *iQuit = [[NSMenuItem alloc] initWithTitle:@"Quit SpaceGuard" action:@selector(menuQuit:) keyEquivalent:@"q"];
    iQuit.target = self;
    [menu addItem:iQuit];

    [menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, sender.bounds.size.height + 4) inView:sender];
}

- (void)menuToggleNightly:(id)sender { [self triggerToggleNightly:![self.snap[@"nightly_installed"] boolValue]]; }
- (void)menuOpenReceipts:(id)sender { [self openPath:self.snap[@"runs_path"]]; }
- (void)menuOpenConfig:(id)sender { [self openPath:self.snap[@"config_path"]]; }
- (void)menuQuit:(id)sender { [[NSApplication sharedApplication] terminate:nil]; }

- (void)openPath:(NSString *)p {
    if (p.length == 0) return;
    NSURL *u = [NSURL fileURLWithPath:p];
    if ([[NSFileManager defaultManager] fileExistsAtPath:p]) {
        [[NSWorkspace sharedWorkspace] openURL:u];
    } else {
        [[NSWorkspace sharedWorkspace] activateFileViewerSelectingURLs:@[[u URLByDeletingLastPathComponent]]];
    }
    [self closePanel];
}

// MARK: - CLI Execution

- (void)flashBanner:(NSString *)text busy:(BOOL)busy {
    self.bannerText = text;
    self.bannerBusy = busy;
    if (self.panel.isVisible) [self rebuildUI];
    if (!busy && text.length > 0) {
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(2.5 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
            if ([self.bannerText isEqualToString:text] && !self.bannerBusy) {
                self.bannerText = nil;
                if (self.panel.isVisible) [self rebuildUI];
            }
        });
    }
}

- (void)refreshSnapshotForce:(BOOL)force {
    [self runCLI:@[@"menubar", @"snapshot"] completion:^(NSData *data, NSString *err) {
        if (err || !data) return;
        NSDictionary *dict = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
        if (![dict isKindOfClass:[NSDictionary class]]) return;
        dispatch_async(dispatch_get_main_queue(), ^{
            BOOL changed = force || ![dict isEqualToDictionary:self.snap];
            self.snap = dict;
            self.lastFetchAt = [NSDate date];
            [self updateStatusItem:dict];
            if (changed && self.panel.isVisible) [self rebuildUI];
        });
    }];
}

- (void)triggerRescan {
    if (self.busy) return;
    self.busy = YES;
    [self flashBanner:@"Scanning SSD…" busy:YES];
    [self runCLI:@[@"scan", @"--json", @"--save"] completion:^(NSData *data, NSString *err) {
        dispatch_async(dispatch_get_main_queue(), ^{
            self.busy = NO;
            [self flashBanner:(err ? err : @"Scan updated") busy:NO];
            [self refreshSnapshotForce:YES];
        });
    }];
}

- (void)triggerLosslessPass {
    if (self.busy) return;
    self.busy = YES;
    [self flashBanner:@"Running lossless shrink…" busy:YES];
    NSMutableArray *args = [@[@"nightly", @"--apply"] mutableCopy];
    NSNumber *estimate = self.snap[@"lossless_est_bytes"];
    if ([self.snap[@"has_scan"] boolValue] && [estimate isKindOfClass:[NSNumber class]]) {
        [args addObjectsFromArray:@[@"--displayed-estimate-bytes", estimate.stringValue]];
    }
    [self runCLI:args completion:^(NSData *data, NSString *err) {
        dispatch_async(dispatch_get_main_queue(), ^{
            self.busy = NO;
            [self flashBanner:(err ? err : @"Lossless pass complete") busy:NO];
            [self refreshSnapshotForce:YES];
        });
    }];
}

- (void)triggerReleaseBallast {
    if (self.busy) return;
    self.busy = YES;
    [self flashBanner:@"Releasing emergency ballast…" busy:YES];
    [self runCLI:@[@"ballast", @"release"] completion:^(NSData *data, NSString *err) {
        dispatch_async(dispatch_get_main_queue(), ^{
            self.busy = NO;
            [self flashBanner:(err ? err : @"Ballast released") busy:NO];
            [self refreshSnapshotForce:YES];
        });
    }];
}

- (void)triggerToggleNightly:(BOOL)enable {
    if (self.busy) return;
    self.busy = YES;
    NSArray *args = enable ? @[@"daemon", @"install", @"--nightly-only", @"--apply"] : @[@"daemon", @"uninstall", @"--nightly-only"];
    [self runCLI:args completion:^(NSData *data, NSString *err) {
        dispatch_async(dispatch_get_main_queue(), ^{
            self.busy = NO;
            [self flashBanner:(err ? err : (enable ? @"Overnight protection enabled" : @"Overnight protection paused")) busy:NO];
            [self refreshSnapshotForce:YES];
        });
    }];
}

- (void)runCLI:(NSArray<NSString *> *)args completion:(void (^)(NSData *, NSString *))completion {
    NSString *bin = self.binaryPath;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        NSTask *task = [[NSTask alloc] init];
        task.executableURL = [NSURL fileURLWithPath:bin];
        task.arguments = args;
        NSMutableDictionary *env = [NSMutableDictionary dictionaryWithDictionary:[NSProcessInfo processInfo].environment];
        NSString *curPath = env[@"PATH"] ?: @"/usr/bin:/bin:/usr/sbin:/sbin";
        if (![curPath containsString:@"/opt/homebrew/bin"]) {
            env[@"PATH"] = [@"/opt/homebrew/bin:/usr/local/bin:" stringByAppendingString:curPath];
        }
        task.environment = env;
        NSPipe *outPipe = [NSPipe pipe];
        NSPipe *errPipe = [NSPipe pipe];
        task.standardOutput = outPipe;
        task.standardError = errPipe;
        NSError *launchErr = nil;
        if (![task launchAndReturnError:&launchErr]) {
            completion(nil, launchErr.localizedDescription);
            return;
        }
        NSData *outData = [outPipe.fileHandleForReading readDataToEndOfFile];
        NSData *errData = [errPipe.fileHandleForReading readDataToEndOfFile];
        [task waitUntilExit];
        if (task.terminationStatus != 0) {
            NSString *msg = [[NSString alloc] initWithData:errData encoding:NSUTF8StringEncoding];
            msg = [msg stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
            completion(nil, msg.length > 0 ? msg : @"Command failed");
        } else {
            completion(outData, nil);
        }
    });
}

@end

int main(int argc, const char *argv[]) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        SpaceGuardApp *delegate = [[SpaceGuardApp alloc] init];
        app.delegate = delegate;
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        [app run];
    }
    return 0;
}
