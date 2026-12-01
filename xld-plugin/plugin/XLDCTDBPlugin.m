//
//  XLDCTDBPlugin
//
//  XLD has no generic "tool" plugin API: it only knows decoder bundles
//  (XLDDecoder protocol) and output bundles (XLDOutput protocol). But it calls
//  -[NSBundle load] on every bundle in the PlugIns folders that declares an
//  NSPrincipalClass, so our code gets loaded into the XLD process even though
//  we implement neither protocol. From +load we wait for the app to finish
//  launching and add our own menu items.
//
//  Everything we use from XLD is looked up by name at runtime and checked
//  first; if a future XLD lacks it, the feature is disabled instead of crashing.
//

#import <Cocoa/Cocoa.h>
#import "CTDBDecoderGlue.h"
#import "CTDBVerifyWindowController.h"
#import "libctdbbridge.h"

@interface XLDCTDBPlugin : NSObject <NSMenuItemValidation>
@end

@implementation XLDCTDBPlugin

+ (void)load
{
	/* XLD's command line mode loads plugins too; no NSApp there, and this
	   notification never fires. */
	[[NSNotificationCenter defaultCenter] addObserver:self
											 selector:@selector(appDidFinishLaunching:)
												 name:NSApplicationDidFinishLaunchingNotification
											   object:nil];
}

+ (BOOL)canLoadThisBundle
{
	return YES;
}

+ (instancetype)sharedPlugin
{
	static XLDCTDBPlugin *shared = nil;
	if(!shared) shared = [[XLDCTDBPlugin alloc] init];
	return shared;
}

+ (void)appDidFinishLaunching:(NSNotification *)note
{
	if(!CTDBInstallXLDDecoders()) {
		NSLog(@"[XLDCTDBPlugin] this XLD version does not expose its decoders; plugin disabled");
		return;
	}
	[[self sharedPlugin] installMenuItems];
	[[self sharedPlugin] runAutotestIfRequested];
}

/* Returns the menu containing an item with this action, and the item's index. */
static NSMenu *MenuWithAction(SEL action, NSInteger *index)
{
	for(NSMenuItem *top in [[NSApp mainMenu] itemArray]) {
		NSMenu *sub = [top submenu];
		for(NSInteger i = [sub numberOfItems] - 1; i >= 0; i--) {
			if([[sub itemAtIndex:i] action] == action) {
				*index = i;
				return sub;
			}
		}
	}
	return nil;
}

- (void)installMenuItems
{
	NSMenuItem *openItem = [[NSMenuItem alloc] initWithTitle:@"Verify with CTDB"
													  action:@selector(verifyOpenDisc:)
											   keyEquivalent:@""];
	[openItem setTarget:self];
	NSMenuItem *windowItem = [[NSMenuItem alloc] initWithTitle:@"CTDB Verify…"
														action:@selector(showVerifyWindow:)
												 keyEquivalent:@""];
	[windowItem setTarget:self];

	NSInteger index = 0;
	NSMenu *fileMenu = MenuWithAction(NSSelectorFromString(@"checkAccurateRip:"), &index);
	if(!fileMenu) {
		/* Fall back to the second top-level menu, which is File. */
		fileMenu = [[[NSApp mainMenu] itemAtIndex:1] submenu];
		index = [fileMenu numberOfItems] - 1;
	}
	[fileMenu insertItem:openItem atIndex:index + 1];

	/* The window goes next to "Log Checker…" in the application menu when the
	   log checker plugin is installed, otherwise next to our other item. */
	NSMenu *appMenu = MenuWithAction(NSSelectorFromString(@"logChecker"), &index);
	if(appMenu) [appMenu insertItem:windowItem atIndex:index + 1];
	else [fileMenu insertItem:windowItem atIndex:[fileMenu indexOfItem:openItem] + 1];
}

/* The file or folder XLD currently has open in its main window, or nil. */
- (NSString *)openDiscPath
{
	@try {
		id controller = [NSApp delegate];
		id cueParser = [[controller valueForKey:@"discView"] valueForKey:@"cueParser"];
		id path = [cueParser valueForKey:@"representedFilename"];
		return [path isKindOfClass:[NSString class]] ? path : nil;
	}
	@catch(NSException *e) {
		return nil;
	}
}

- (BOOL)validateMenuItem:(NSMenuItem *)item
{
	if([item action] == @selector(verifyOpenDisc:)) return [self openDiscPath] != nil;
	return YES;
}

- (void)verifyOpenDisc:(id)sender
{
	NSString *path = [self openDiscPath];
	if(!path) return;
	if(![CTDBVerifyWindowController canVerifyPath:path]) {
		NSAlert *alert = [[NSAlert alloc] init];
		[alert setMessageText:@"CTDB verification needs a CUE file or a folder"];
		[alert setInformativeText:@"The item open in XLD is a single audio file. Open its CUE sheet or its folder instead. "
								   "Files with an embedded cue sheet are not supported yet."];
		[alert runModal];
		return;
	}
	[[CTDBVerifyWindowController sharedController] verifyPath:path completion:nil];
}

- (void)showVerifyWindow:(id)sender
{
	[[CTDBVerifyWindowController sharedController] showWindow:nil];
}

/* For automated tests. XLDCTDB_AUTOTEST is a path to verify, or "@open" to
   verify what XLD has open (as the menu item does). The report is written to
   XLDCTDB_AUTOTEST_OUT (and a picture of the window to XLDCTDB_AUTOTEST_PNG,
   if set) and XLD quits. See scripts/xld-autotest.sh. */
- (void)runAutotestIfRequested
{
	const char *target = getenv("XLDCTDB_AUTOTEST");
	const char *outPath = getenv("XLDCTDB_AUTOTEST_OUT");
	if(!target || !outPath) return;
	NSString *out = [NSString stringWithUTF8String:outPath];
	BOOL useOpenDisc = !strcmp(target, "@open");
	NSString *fixedPath = useOpenDisc ? nil : [NSString stringWithUTF8String:target];

	/* Dark-mode text does not show up in the offscreen picture. */
	if(getenv("XLDCTDB_AUTOTEST_PNG") || getenv("XLDCTDB_AUTOTEST_DIALOG_PNG")) [NSApp setAppearance:[NSAppearance appearanceNamed:NSAppearanceNameAqua]];

	/* Give XLD a moment to open any file passed on its command line. */
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 3 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
		NSString *path = useOpenDisc ? [self openDiscPath] : fixedPath;
		void (^finish)(NSString *) = ^(NSString *text) {
			const char *pngPath = getenv("XLDCTDB_AUTOTEST_PNG");
			if(pngPath) {
				NSView *view = [[[CTDBVerifyWindowController sharedController] window] contentView];
				NSBitmapImageRep *rep = [view bitmapImageRepForCachingDisplayInRect:[view bounds]];
				[view cacheDisplayInRect:[view bounds] toBitmapImageRep:rep];
				[[rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}]
					writeToFile:[NSString stringWithUTF8String:pngPath] atomically:YES];
			}
			[text writeToFile:out atomically:YES encoding:NSUTF8StringEncoding error:NULL];
			exit(0);
		};
		if(!path) {
			finish(@"AUTOTEST ERROR: nothing is open in XLD\n");
			return;
		}
		/* XLDCTDB_AUTOTEST_DIALOG_PNG=<file> saves a picture of the repair dialog and quits. */
		const char *dialogPNG = getenv("XLDCTDB_AUTOTEST_DIALOG_PNG");
		if(dialogPNG) {
			NSAlert *alert = [[CTDBVerifyWindowController sharedController] repairDialogForPath:path];
			[alert layout];
			NSView *view = [[alert window] contentView];
			NSBitmapImageRep *rep = [view bitmapImageRepForCachingDisplayInRect:[view bounds]];
			[view cacheDisplayInRect:[view bounds] toBitmapImageRep:rep];
			[[rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}]
				writeToFile:[NSString stringWithUTF8String:dialogPNG] atomically:YES];
			finish(@"dialog saved\n");
			return;
		}

		void (^done)(NSString *, NSString *) = ^(NSString *report, NSString *error) {
			finish(error ? [NSString stringWithFormat:@"%@AUTOTEST ERROR: %@\n", report ? report : @"", error] : report);
		};
		/* XLDCTDB_AUTOTEST_REPAIR=<output folder> repairs into that folder instead of verifying. */
		const char *repairDir = getenv("XLDCTDB_AUTOTEST_REPAIR");
		if(repairDir) {
			[[CTDBVerifyWindowController sharedController] repairPath:path
															 outputDir:[NSString stringWithUTF8String:repairDir]
														   interactive:NO
															completion:done];
		}
		else {
			[[CTDBVerifyWindowController sharedController] verifyPath:path completion:done];
		}
		/* XLDCTDB_AUTOTEST_CANCEL=<seconds> presses the Cancel button after that long. */
		const char *cancelAfter = getenv("XLDCTDB_AUTOTEST_CANCEL");
		if(cancelAfter) {
			dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(atof(cancelAfter) * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
				[[[CTDBVerifyWindowController sharedController] valueForKey:@"actionButton"] performClick:nil];
			});
		}
	});
}

@end
