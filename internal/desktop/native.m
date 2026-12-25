#import <Cocoa/Cocoa.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#import <UserNotifications/UserNotifications.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>

#include "_cgo_export.h"
#include "native.h"

static NSString *str(const char *s) { return [NSString stringWithUTF8String:s] ?: @""; }
static NSWindow *win(void *w) { return (__bridge NSWindow *)w; }

// ---------- Geometry ----------

// AppKit's origin is the bottom left of the first screen, which is the one with the menu bar.
static CGFloat mainHeight(void) { return NSMaxY(NSScreen.screens.firstObject.frame); }

static ug_rect flipped(NSRect r) {
	return (ug_rect){r.origin.x, mainHeight() - NSMaxY(r), r.size.width, r.size.height};
}

int ug_screens(ug_screen *out, int max) {
	int n = 0;
	for (NSScreen *s in NSScreen.screens) {
		if (n == max) break;
		out[n++] = (ug_screen){flipped(s.frame), flipped(s.visibleFrame)};
	}
	return n;
}

ug_rect ug_cursor(void) {
	NSPoint p = NSEvent.mouseLocation;
	return flipped(NSMakeRect(p.x, p.y, 0, 0));
}

// ---------- Windows ----------

// Makes a BOOL method of one object answer a fixed value. The class's method is replaced once and
// asks each object: giving the object a subclass of its own instead makes AppKit abort.
static void answer(id object, SEL method, BOOL value) {
	NSNumber *had = objc_getAssociatedObject(object, method);
	objc_setAssociatedObject(object, method, @(value), OBJC_ASSOCIATION_RETAIN);
	if (had) return;
	static NSMutableSet *replaced;
	if (!replaced) replaced = [NSMutableSet new];
	NSString *key = [NSString stringWithFormat:@"%@ %@", [object class], NSStringFromSelector(method)];
	if ([replaced containsObject:key]) return;
	[replaced addObject:key];
	Method m = class_getInstanceMethod([object class], method);
	BOOL (*was)(id, SEL, void *) = (BOOL (*)(id, SEL, void *))method_getImplementation(m);
	IMP now = imp_implementationWithBlock(^BOOL(id self, void *arg) { // void *: canBecomeKeyWindow passes no argument
		NSNumber *fixed = objc_getAssociatedObject(self, method);
		return fixed ? fixed.boolValue : was(self, method, arg);
	});
	class_replaceMethod([object class], method, now, method_getTypeEncoding(m));
}

static WKWebView *webView(NSView *v) {
	if ([v isKindOfClass:WKWebView.class]) return (WKWebView *)v;
	for (NSView *s in v.subviews) {
		WKWebView *found = webView(s);
		if (found) return found;
	}
	return nil;
}

void ug_never_key(void *window) {
	NSWindow *w = win(window);
	answer(w, @selector(canBecomeKeyWindow), NO);
	// A window that is not key would swallow the first click.
	WKWebView *web = webView(w.contentView);
	if (web) answer(web, @selector(acceptsFirstMouse:), YES);
}

void ug_place(void *window, ug_rect r) {
	NSRect f = NSMakeRect(round(r.x), round(mainHeight() - r.y - r.h), round(r.w), round(r.h));
	[win(window) setFrame:f display:YES];
	[win(window) invalidateShadow];
}

void ug_show(void *window, bool focus) {
	NSWindow *w = win(window);
	if (focus) {
		[NSApp activateIgnoringOtherApps:YES];
		[w makeKeyAndOrderFront:nil];
	} else {
		if (NSApp.hidden) [NSApp unhideWithoutActivation]; // a hidden app's windows stay away
		[w orderFrontRegardless];
	}
	[w invalidateShadow];
}

void ug_hide(void *window) { [win(window) orderOut:nil]; }
bool ug_visible(void *window) { return win(window).visible; }
void ug_hide_app(void) { [NSApp hide:nil]; }

void ug_set_dark(bool dark) {
	NSApp.appearance = [NSAppearance appearanceNamed:dark ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua];
}

// ---------- Menus ----------

@interface UGMenuTarget : NSObject
@property(copy) void (^picked)(NSString *);
@end

@implementation UGMenuTarget
- (void)pick:(NSMenuItem *)item { self.picked(item.representedObject); }
@end

// The target must outlive the menu, which does not retain it.
static NSMenu *menuFrom(const char *json, UGMenuTarget *target) {
	NSMenu *menu = [NSMenu new];
	menu.autoenablesItems = NO;
	for (NSDictionary *d in [NSJSONSerialization JSONObjectWithData:[str(json) dataUsingEncoding:NSUTF8StringEncoding] options:0 error:nil]) {
		NSString *label = d[@"Label"];
		if (!label.length) {
			[menu addItem:NSMenuItem.separatorItem];
			continue;
		}
		NSMenuItem *item = [menu addItemWithTitle:label action:@selector(pick:) keyEquivalent:@""];
		item.target = target;
		item.representedObject = d[@"ID"];
		item.enabled = ![d[@"Disabled"] boolValue];
		if ([d[@"Checked"] isKindOfClass:NSNumber.class])
			item.state = [d[@"Checked"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;
	}
	return menu;
}

bool ug_popup_menu(const char *json) {
	static UGMenuTarget *target; // kept: AppKit may send the action after the menu has closed
	if (!target) {
		target = [UGMenuTarget new];
		target.picked = ^(NSString *id) { ugPopupPicked((char *)id.UTF8String); };
	}
	return [menuFrom(json, target) popUpMenuPositioningItem:nil atLocation:NSEvent.mouseLocation inView:nil];
}

@interface UGStatus : NSObject
@property NSStatusItem *item;
@property NSMenu *menu;
@property UGMenuTarget *target;
@end

@implementation UGStatus
- (void)click:(id)sender {
	NSEvent *e = NSApp.currentEvent;
	if (e.type != NSEventTypeRightMouseUp && !(e.modifierFlags & NSEventModifierFlagControl)) {
		ugIconClicked();
		return;
	}
	self.item.menu = self.menu;
	[self.item.button performClick:nil]; // returns when the menu closes
	self.item.menu = nil;
}
@end

static UGStatus *status;

void ug_status_set(const char *title, const char *tooltip, const char *menu) {
	if (!status) {
		status = [UGStatus new];
		status.target = [UGMenuTarget new];
		status.target.picked = ^(NSString *id) { ugMenuPicked((char *)id.UTF8String); };
		status.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
		status.item.button.target = status;
		status.item.button.action = @selector(click:);
		[status.item.button sendActionOn:NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp];
	}
	status.item.button.title = str(title);
	status.item.button.toolTip = str(tooltip);
	status.menu = menuFrom(menu, status.target);
}

bool ug_status_rect(ug_rect *out) {
	NSWindow *w = status.item.button.window;
	// A full menu bar, or a menu bar app that hides icons, parks it off every screen; and a new icon is not
	// in the menu bar yet. visibleFrame would not do: it reaches the top when the menu bar hides itself.
	const CGFloat tallestMenuBar = 64;
	if (!w || !w.screen || NSMidY(w.frame) < NSMaxY(w.screen.frame) - tallestMenuBar) return false;
	*out = flipped(w.frame);
	return true;
}

// ---------- Dialogs ----------

bool ug_ask(const char *title, const char *body, const char *ok, const char *cancel, bool warning) {
	NSAlert *a = [NSAlert new];
	a.messageText = str(title);
	a.informativeText = str(body);
	a.alertStyle = warning ? NSAlertStyleWarning : NSAlertStyleInformational;
	[a addButtonWithTitle:str(ok)];
	if (*cancel) [a addButtonWithTitle:str(cancel)];
	[NSApp activateIgnoringOtherApps:YES];
	return [a runModal] == NSAlertFirstButtonReturn;
}

char *ug_pick_app(void) {
	NSOpenPanel *p = [NSOpenPanel openPanel];
	p.directoryURL = [NSURL fileURLWithPath:@"/Applications"];
	p.allowedContentTypes = @[ UTTypeApplicationBundle ];
	[NSApp activateIgnoringOtherApps:YES];
	return [p runModal] == NSModalResponseOK && p.URL ? strdup(p.URL.fileSystemRepresentation) : NULL;
}

// ---------- Dragging ----------

@interface UGDragSource : NSObject <NSDraggingSource>
@end

@implementation UGDragSource
- (NSDragOperation)draggingSession:(NSDraggingSession *)s sourceOperationMaskForDraggingContext:(NSDraggingContext)c {
	return c == NSDraggingContextOutsideApplication ? NSDragOperationCopy | NSDragOperationLink | NSDragOperationGeneric : NSDragOperationNone;
}
@end

void ug_drag_file(void *window, const char *path) {
	static UGDragSource *source; // kept: a session does not retain it
	if (!source) source = [UGDragSource new];
	NSWindow *w = win(window);
	NSPoint at = [w convertPointFromScreen:NSEvent.mouseLocation];
	// The page asks a moment after the mouse event, so it is no longer the current one.
	NSEvent *e = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDragged location:at modifierFlags:0
	                               timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:w.windowNumber
	                                 context:nil eventNumber:0 clickCount:1 pressure:1];
	if (!(NSEvent.pressedMouseButtons & 1)) return; // let go already
	NSDraggingItem *item = [[NSDraggingItem alloc] initWithPasteboardWriter:[NSURL fileURLWithPath:str(path)]];
	CGFloat side = 64;
	NSImage *icon = [NSWorkspace.sharedWorkspace iconForFile:str(path)];
	[item setDraggingFrame:NSMakeRect(at.x - side / 2, at.y - side / 2, side, side) contents:icon];
	[w.contentView beginDraggingSessionWithItems:@[ item ] event:e source:source];
}

// ---------- Notifications ----------

@interface UGNotifications : NSObject <UNUserNotificationCenterDelegate>
@end

@implementation UGNotifications
- (void)userNotificationCenter:(UNUserNotificationCenter *)c
       willPresentNotification:(UNNotification *)n
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))done {
	done(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList); // even while the panel is open
}
@end

bool ug_notify(const char *title, const char *body) {
	@autoreleasepool { // a Go thread has none of its own
		if (!NSBundle.mainBundle.bundleIdentifier) return false; // the center throws without one
		static UGNotifications *delegate;
		UNUserNotificationCenter *center = UNUserNotificationCenter.currentNotificationCenter;
		static dispatch_once_t once;
		dispatch_once(&once, ^{ center.delegate = delegate = [UGNotifications new]; });

		UNMutableNotificationContent *content = [UNMutableNotificationContent new];
		content.title = str(title);
		content.body = str(body);
		UNNotificationRequest *request = [UNNotificationRequest requestWithIdentifier:NSUUID.UUID.UUIDString content:content trigger:nil];

		__block UNNotificationSettings *settings;
		dispatch_semaphore_t got = dispatch_semaphore_create(0);
		[center getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *s) {
			settings = s;
			dispatch_semaphore_signal(got);
		}];
		if (dispatch_semaphore_wait(got, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC))) return false;
		switch (settings.authorizationStatus) {
		case UNAuthorizationStatusAuthorized:
		case UNAuthorizationStatusProvisional:
			[center addNotificationRequest:request withCompletionHandler:nil];
			return settings.alertSetting == UNNotificationSettingEnabled || settings.notificationCenterSetting == UNNotificationSettingEnabled;
		case UNAuthorizationStatusNotDetermined:
			// The user may take a while; this message is shown another way.
			[center requestAuthorizationWithOptions:UNAuthorizationOptionAlert completionHandler:^(BOOL granted, NSError *error) {}];
			return false;
		default:
			return false;
		}
	}
}
