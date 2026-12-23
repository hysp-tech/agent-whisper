//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import "_cgo_export.h"

@interface GhostPlexWindow : NSObject <WKScriptMessageHandlerWithReply, WKNavigationDelegate, NSWindowDelegate, NSApplicationDelegate>
@property uintptr_t session;
@property(retain) dispatch_queue_t requests;
@end

@implementation GhostPlexWindow
- (void)webView:(WKWebView *)view decidePolicyForNavigationAction:(WKNavigationAction *)action
 decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
    // Only the initial in-memory document, never links, drops or subframes.
    BOOL local = action.targetFrame.mainFrame && [action.request.URL.absoluteString isEqualToString:@"about:blank"];
    decide(local ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message
            replyHandler:(void (^)(id, NSString *))reply {
    if (!message.frameInfo.mainFrame || ![message.body isKindOfClass:NSString.class]) {
        reply(nil, @"Invalid dashboard request");
        return;
    }
    NSString *request = message.body;
    // A busy SQLite writer must not block window events. Keep request order.
    dispatch_async(self.requests, ^{
        @autoreleasepool {
            char *json = dashboardRequest(self.session, (char *)request.UTF8String);
            NSString *result = [NSString stringWithUTF8String:json];
            free(json);
            dispatch_async(dispatch_get_main_queue(), ^{ reply(result, nil); });
        }
    });
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    // Let Go cancel and reap any active CLI processes on Cmd-Q too.
    [sender.mainWindow close];
    return NSTerminateCancel;
}

- (void)windowWillClose:(NSNotification *)notification {
    [NSApp stop:nil];
    // Also wake nextEventMatchingMask: if the close came from a menu or a
    // callback rather than a mouse event. Otherwise the CLI can sit idle.
    [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
        location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0
        context:nil subtype:0 data1:0 data2:0] atStart:YES];
}
@end

// Command-line applications have no default Edit menu for WebKit shortcuts.
static NSMenu *submenu(NSMenu *bar, NSString *title) {
    NSMenuItem *item = [bar addItemWithTitle:title action:nil keyEquivalent:@""];
    item.submenu = [[NSMenu alloc] initWithTitle:title];
    return item.submenu;
}

void showDashboard(uintptr_t session, const char *html) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        NSImage *icon = NSApp.applicationIconImage;
        NSMenu *bar = [[NSMenu alloc] init];
        NSMenu *app = submenu(bar, @"GhostPlex");
        [app addItemWithTitle:@"Close Window" action:@selector(performClose:) keyEquivalent:@"w"];
        [app addItemWithTitle:@"Quit GhostPlex" action:@selector(terminate:) keyEquivalent:@"q"];
        NSMenu *edit = submenu(bar, @"Edit");
        [edit addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
        [edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
        [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
        [edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
        [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
        NSApp.mainMenu = bar;

        GhostPlexWindow *bridge = [[GhostPlexWindow alloc] init];
        NSApp.delegate = bridge;
        bridge.session = session;
        bridge.requests = dispatch_queue_create("ghostplex.dashboard", DISPATCH_QUEUE_SERIAL);
        WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
        config.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
        [config.userContentController addScriptMessageHandlerWithReply:bridge contentWorld:WKContentWorld.pageWorld name:@"ghostplex"];
        NSRect screen = NSScreen.mainScreen.visibleFrame;
        NSRect frame = NSMakeRect(0, 0, MIN(1240, screen.size.width - 44), MIN(810, screen.size.height - 72));
        NSWindow *window = [[NSWindow alloc] initWithContentRect:frame
            styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
            backing:NSBackingStoreBuffered defer:NO];
        window.title = @"GhostPlex";
        window.delegate = bridge;
        window.contentMinSize = NSMakeSize(780, 520);
        window.releasedWhenClosed = NO;
        WKWebView *view = [[WKWebView alloc] initWithFrame:frame configuration:config];
        view.navigationDelegate = bridge;
        window.contentView = view;
        [view loadHTMLString:[NSString stringWithUTF8String:html] baseURL:nil];
        [window center];
        if (icon != nil) {
            NSApp.applicationIconImage = icon;
        }
        [window makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
        [NSApp run];
        dispatch_sync(bridge.requests, ^{});
    }
}
