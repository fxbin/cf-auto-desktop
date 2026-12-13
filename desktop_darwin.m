/**
 * [INPUT]: AppKit 生命周期和 Go 发送的状态快照
 * [OUTPUT]: 菜单栏、设置窗口、文件选择与剪贴板操作
 * [POS]: 主线程持有原生控件，所有业务命令交给 app.go
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
#import <AppKit/AppKit.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#import "_cgo_export.h"

static void sendAction(NSString *name, NSString *value) {
    desktopAction((char *)name.UTF8String, (char *)value.UTF8String);
}

static NSTextField *label(NSString *text, CGFloat size, BOOL bold) {
    NSTextField *v = [NSTextField labelWithString:text];
    v.font = [NSFont systemFontOfSize:size weight:bold ? NSFontWeightSemibold : NSFontWeightRegular];
    v.textColor = bold ? NSColor.labelColor : NSColor.secondaryLabelColor;
    v.lineBreakMode = NSLineBreakByTruncatingMiddle;
    return v;
}

static NSView *space(void) {
    NSView *v = [NSView new];
    [v.widthAnchor constraintGreaterThanOrEqualToConstant:1].active = YES;
    return v;
}

static NSStackView *row(NSArray *items) {
    NSStackView *s = [NSStackView stackViewWithViews:items];
    s.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    s.alignment = NSLayoutAttributeCenterY;
    s.spacing = 10;
    s.detachesHiddenViews = NO;
    return s;
}

static BOOL confirm(NSString *title, NSString *detail) {
    NSAlert *alert = [NSAlert new];
    alert.messageText = title;
    alert.informativeText = detail;
    [alert addButtonWithTitle:@"继续"];
    [alert addButtonWithTitle:@"取消"];
    return alert.runModal == NSAlertFirstButtonReturn;
}

@interface Desktop : NSObject <NSApplicationDelegate, NSWindowDelegate>
@property BOOL background;
@property NSStatusItem *item;
@property NSMenuItem *summary;
@property NSWindow *window;
@property NSTextField *status, *file, *tool;
@property NSButton *login, *automatic, *light;
@property NSPopUpButton *nodes, *hours;
@property NSTextView *logView;
@property NSMutableArray<NSString *> *lines;
@property NSMutableArray<NSControl *> *controls;
@property NSDictionary *state;
@property BOOL busy, scanning, quitting;
@end

@implementation Desktop
- (NSMenuItem *)menuItem:(NSString *)title command:(NSString *)cmd key:(NSString *)key {
    NSMenuItem *m = [[NSMenuItem alloc] initWithTitle:title action:@selector(command:) keyEquivalent:key];
    m.target = self;
    m.identifier = cmd;
    return m;
}

- (void)applicationDidFinishLaunching:(NSNotification *)note {
    self.lines = [NSMutableArray array];
    self.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
    NSStatusBarButton *b = self.item.button;
    b.image = [NSImage imageWithSystemSymbolName:@"cloud.bolt" accessibilityDescription:@"CF Auto Desktop"];
    if (!b.image) b.title = @"CF";
    NSMenu *menu = [NSMenu new];
    menu.autoenablesItems = NO;
    self.summary = [menu addItemWithTitle:@"CF Auto Desktop" action:nil keyEquivalent:@""];
    self.summary.enabled = NO;
    [menu addItem:[self menuItem:@"打开主窗口…" command:@"show" key:@","]];
    [menu addItem:NSMenuItem.separatorItem];
    [menu addItem:[self menuItem:@"立即扫描并应用" command:@"scan" key:@""]];
    [menu addItem:[self menuItem:@"停止扫描" command:@"stop" key:@""]];
    [menu addItem:[self menuItem:@"复制订阅 URL" command:@"copy" key:@""]];
    [menu addItem:[self menuItem:@"打开工作目录" command:@"folder" key:@""]];
    [menu addItem:NSMenuItem.separatorItem];
    [menu addItem:[self menuItem:@"退出 CF Auto Desktop" command:@"quit" key:@"q"]];
    self.item.menu = menu;

    NSMenu *main = [NSMenu new];
    NSMenuItem *app = [main addItemWithTitle:@"" action:nil keyEquivalent:@""];
    app.submenu = [NSMenu new];
    [app.submenu addItemWithTitle:@"关闭窗口" action:@selector(performClose:) keyEquivalent:@"w"];
    [app.submenu addItemWithTitle:@"退出 CF Auto Desktop" action:@selector(terminate:) keyEquivalent:@"q"];
    NSApp.mainMenu = main;
    if (!self.background) [self show];
    sendAction(@"start", @"");
}

- (BOOL)applicationShouldHandleReopen:(NSApplication *)app hasVisibleWindows:(BOOL)visible {
    [self show];
    return NO;
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)app {
    if (!self.quitting) {
        self.quitting = YES;
        sendAction(@"quit", @"");
    }
    return NSTerminateLater;
}

- (NSButton *)button:(NSString *)title command:(NSString *)cmd {
    NSButton *b = [NSButton buttonWithTitle:title target:self action:@selector(command:)];
    b.identifier = cmd;
    [self.controls addObject:b];
    return b;
}

- (NSButton *)check:(NSString *)title command:(NSString *)cmd {
    NSButton *b = [NSButton checkboxWithTitle:title target:self action:@selector(command:)];
    b.identifier = cmd;
    [self.controls addObject:b];
    return b;
}

- (void)show {
    if (!self.window) [self buildWindow];
    [self.window makeKeyAndOrderFront:nil];
    if (@available(macOS 14.0, *)) [NSApp activate];
    else [NSApp activateIgnoringOtherApps:YES];
}

- (void)windowWillClose:(NSNotification *)note {
    self.window = nil;
    self.controls = nil;
    self.status = self.file = self.tool = nil;
    self.login = self.automatic = self.light = nil;
    self.nodes = self.hours = nil;
    self.logView = nil;
}

- (void)buildWindow {
    self.controls = [NSMutableArray array];
    self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0,0,650,582)
        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable
        backing:NSBackingStoreBuffered defer:NO];
    self.window.releasedWhenClosed = NO;
    self.window.title = @"CF Auto Desktop";
    self.window.delegate = self;
    [self.window center];
    self.status = label(@"启动中",12,NO);
    self.file = label(@"未导入",13,NO);
    self.tool = label(@"未安装",13,NO);
    self.nodes = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    [self.nodes.widthAnchor constraintEqualToConstant:310].active = YES;
    [self.nodes setContentCompressionResistancePriority:200 forOrientation:NSLayoutConstraintOrientationHorizontal];
    self.hours = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    for (NSNumber *n in @[@3,@6,@12,@24]) {
        [self.hours addItemWithTitle:[NSString stringWithFormat:@"每 %@ 小时",n]];
        self.hours.lastItem.tag = n.integerValue;
    }
    self.hours.identifier = @"hours";
    self.hours.target = self;
    self.hours.action = @selector(command:);
    [self.controls addObjectsFromArray:@[self.nodes,self.hours]];
    self.automatic = [self check:@"定时扫描并应用" command:@"auto"];
    self.light = [self check:@"轻量扫描" command:@"light"];
    self.login = [self check:@"登录后在菜单栏启动" command:@"login"];
    NSButton *scan = [self button:@"立即扫描并应用" command:@"scan"];
    scan.bezelColor = NSColor.controlAccentColor;
    NSImageView *cloud = [NSImageView imageViewWithImage:[NSImage imageWithSystemSymbolName:@"cloud.bolt.fill" accessibilityDescription:nil]];
    cloud.contentTintColor = NSColor.controlAccentColor;
    cloud.symbolConfiguration = [NSImageSymbolConfiguration configurationWithPointSize:23 weight:NSFontWeightMedium];
    NSScrollView *scroll = [NSTextView scrollableTextView];
    scroll.borderType = NSBezelBorder;
    scroll.hasVerticalScroller = YES;
    self.logView = scroll.documentView;
    self.logView.editable = NO;
    self.logView.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    self.logView.textContainerInset = NSMakeSize(6,6);
    [self renderLog];

    NSArray *rows = @[
        row(@[cloud,label(@"Cloudflare 接入优选",19,YES),space(),self.status]),
        row(@[label(@"原始配置",13,YES),self.file,space(),[self button:@"导入 YAML…" command:@"import"]]),
        row(@[label(@"原始节点",13,YES),self.nodes,space(),[self button:@"生成 Clash 配置" command:@"generate"]]),
        row(@[label(@"测速工具",13,YES),self.tool,space(),[self button:@"下载官方 cfst" command:@"download"],[self button:@"手动导入…" command:@"tool"]]),
        row(@[self.automatic,self.hours,self.light,space(),self.login]),
        row(@[scan,[self button:@"仅预览" command:@"preview"],[self button:@"停止" command:@"stop"],space(),[self button:@"复制订阅 URL" command:@"copy"]]),
        row(@[[self button:@"打开生成的配置" command:@"config"],[self button:@"工作目录" command:@"folder"],space(),[self button:@"回滚候选池…" command:@"rollback"]]),
        row(@[label(@"运行日志",13,YES),space(),label(@"仅保留最近 150 条",11,NO)]),
        scroll,
        row(@[label(@"关窗后继续运行。点击菜单栏的云朵图标可再次打开，⌘Q 退出。",12,NO),space()])
    ];
    NSStackView *stack = [NSStackView stackViewWithViews:rows];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.alignment = NSLayoutAttributeLeading;
    stack.spacing = 12;
    stack.translatesAutoresizingMaskIntoConstraints = NO;
    NSView *v = self.window.contentView;
    [v addSubview:stack];
    [NSLayoutConstraint activateConstraints:@[
        [stack.topAnchor constraintEqualToAnchor:v.topAnchor constant:18],
        [stack.bottomAnchor constraintEqualToAnchor:v.bottomAnchor constant:-16],
        [stack.leadingAnchor constraintEqualToAnchor:v.leadingAnchor constant:24],
        [stack.trailingAnchor constraintEqualToAnchor:v.trailingAnchor constant:-24]
    ]];
    for (NSView *view in rows) [view.widthAnchor constraintEqualToAnchor:stack.widthAnchor].active = YES;
    for (NSTextField *text in @[self.file,self.status]) {
        [text.widthAnchor constraintLessThanOrEqualToConstant:320].active = YES;
    }
    [self render];
}

- (void)command:(id)sender {
    NSString *cmd = [sender identifier];
    if ([cmd isEqual:@"show"]) { [self show]; return; }
    if ([cmd isEqual:@"quit"]) { [NSApp terminate:nil]; return; }
    NSString *value = @"";
    if ([cmd isEqual:@"import"] || [cmd isEqual:@"tool"]) {
        NSOpenPanel *panel = [NSOpenPanel openPanel];
        if ([cmd isEqual:@"import"]) panel.allowedContentTypes = @[UTTypeYAML];
        if ([panel runModal] != NSModalResponseOK) return;
        value = panel.URL.path;
        if ([cmd isEqual:@"tool"] && !confirm(@"导入本地测速工具？",@"扫描时会执行此文件。请确认来源可信，且同目录有 ip.txt。")) return;
    } else if ([cmd isEqual:@"generate"]) {
        value = self.nodes.titleOfSelectedItem ?: @"";
    } else if ([cmd isEqual:@"hours"]) {
        value = @(self.hours.selectedTag).stringValue;
    } else if ([cmd isEqual:@"download"]) {
        if (!confirm(@"下载官方测速工具？",@"从 GitHub 的 XIU2/CloudflareSpeedTest 下载最新发布版，校验 SHA256 后安装。")) return;
    } else if ([cmd isEqual:@"rollback"]) {
        if (!confirm(@"恢复上一次候选池？",@"当前候选池将备份，可再次回滚。")) return;
    } else if ([sender isKindOfClass:NSButton.class]) {
        value = [(NSButton *)sender state] == NSControlStateValueOn ? @"1" : @"0";
    }
    sendAction(cmd,value);
}

- (void)renderLog {
    if (!self.logView) return;
    self.logView.string = [self.lines componentsJoinedByString:@"\n"];
    [self.logView scrollRangeToVisible:NSMakeRange(self.logView.string.length,0)];
}

- (void)render {
    NSDictionary *s = self.state;
    NSString *status = self.scanning ? @"扫描中…" : self.busy ? @"处理中…" : s[@"status"] ?: @"启动中";
    self.summary.title = [@"CF Auto · " stringByAppendingString:[status substringToIndex:MIN(status.length,32)]];
    self.item.button.toolTip = self.summary.title;
    for (NSMenuItem *m in self.item.menu.itemArray) {
        if (!m.identifier || [m.identifier isEqual:@"show"] || [m.identifier isEqual:@"quit"]) continue;
        m.enabled = [m.identifier isEqual:@"stop"] ? self.scanning : !self.busy;
    }
    if (!self.window) return;
    self.status.stringValue = status;
    self.status.toolTip = status;
    for (NSControl *c in self.controls) c.enabled = [c.identifier isEqual:@"stop"] ? self.scanning : !self.busy;
    if (!s) return;
    self.login.state = [s[@"login"] boolValue];
    self.light.state = [s[@"light"] boolValue];
    self.automatic.state = [s[@"auto"] boolValue];
    [self.hours selectItemWithTag:[s[@"hours"] integerValue]];
    self.tool.stringValue = [s[@"installed"] boolValue] ? @"已安装 cfst" : @"未安装";
    NSString *file = s[@"file"];
    self.file.stringValue = file.length ? file.lastPathComponent : @"请选择 Clash YAML";
    self.file.toolTip = file;
    NSArray *nodes = [s[@"nodes"] isKindOfClass:NSArray.class] ? s[@"nodes"] : @[];
    if (![self.nodes.itemTitles isEqual:nodes]) {
        [self.nodes removeAllItems];
        [self.nodes addItemsWithTitles:nodes];
        [self.nodes selectItemWithTitle:s[@"selected"]];
    }
}

- (void)receive:(NSDictionary *)event {
    if (event[@"quit"]) { [NSApp replyToApplicationShouldTerminate:YES]; return; }
    if (event[@"log"]) {
        [self.lines addObject:event[@"log"]];
        if (self.lines.count > 150) [self.lines removeObjectAtIndex:0];
        [self renderLog];
    }
    if (event[@"copy"]) {
        [NSPasteboard.generalPasteboard clearContents];
        [NSPasteboard.generalPasteboard setString:event[@"copy"] forType:NSPasteboardTypeString];
    }
    if (event[@"folder"]) [NSWorkspace.sharedWorkspace openURL:[NSURL fileURLWithPath:event[@"folder"]]];
    if (event[@"reveal"]) [NSWorkspace.sharedWorkspace activateFileViewerSelectingURLs:@[[NSURL fileURLWithPath:event[@"reveal"]]]];
    if (event[@"busy"]) {
        self.busy = [event[@"busy"] boolValue];
        self.scanning = [event[@"scanning"] boolValue];
        if (event[@"status"]) self.state = event;
        [self render];
    }
}
@end

static Desktop *sharedDesktop;

void updateDesktop(const char *json) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:json length:strlen(json)];
        NSDictionary *event = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
        // 退出期间 AppKit 进入模态循环，主队列上的回调会被推迟。
        [sharedDesktop performSelectorOnMainThread:@selector(receive:)
            withObject:event waitUntilDone:NO
            modes:@[NSRunLoopCommonModes, NSModalPanelRunLoopMode]];
    }
}

void runDesktop(int background) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        sharedDesktop = [Desktop new];
        sharedDesktop.background = background;
        NSApp.delegate = sharedDesktop;
        [NSApp run];
    }
}
