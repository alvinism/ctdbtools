#import "CTDBVerifyWindowController.h"
#import "CTDBDecoderGlue.h"
#import "CTDBRepairWriter.h"
#import "libctdbbridge.h"

@class CTDBVerifyWindowController;

/* Content view that accepts a dropped CUE file or folder. */
@interface CTDBDropView : NSView
@property (weak) CTDBVerifyWindowController *controller;
@end

@interface CTDBVerifyWindowController ()
- (void)handleDroppedPath:(NSString *)path;
- (void)progress:(double)fraction status:(NSString *)status job:(int)job;
- (void)runOn:(NSString *)path completion:(void (^)(NSString *, NSString *))completion
		 work:(char *(^)(int job, char **err))work;
- (void)updateClearButton;
- (void)setReport:(NSString *)text;
- (NSAlert *)destinationAlertWithFormat:(NSString *)formatName;
@end

static NSString *DroppedPath(id <NSDraggingInfo> sender)
{
	NSArray *urls = [[sender draggingPasteboard] readObjectsForClasses:@[[NSURL class]]
															  options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
	if([urls count] != 1) return nil;
	NSString *path = [[urls objectAtIndex:0] path];
	return [CTDBVerifyWindowController canVerifyPath:path] ? path : nil;
}

@implementation CTDBDropView

- (NSDragOperation)draggingEntered:(id <NSDraggingInfo>)sender
{
	return DroppedPath(sender) ? NSDragOperationCopy : NSDragOperationNone;
}

- (BOOL)performDragOperation:(id <NSDraggingInfo>)sender
{
	NSString *path = DroppedPath(sender);
	if(!path) return NO;
	[self.controller handleDroppedPath:path];
	return YES;
}

@end

/* Called by the Go core on one of its own threads. */
static void ProgressCallback(void *context, double fraction, const char *status)
{
	int job = (int)(intptr_t)context;
	NSString *text = status ? [NSString stringWithUTF8String:status] : @"";
	dispatch_async(dispatch_get_main_queue(), ^{
		[[CTDBVerifyWindowController sharedController] progress:fraction status:text job:job];
	});
}

@implementation CTDBVerifyWindowController {
	NSTextField *_pathField;
	NSButton *_chooseButton;
	NSButton *_actionButton;
	NSButton *_repairButton;
	NSButton *_clearButton;
	NSTextField *_destinationField; /* in the repair dialog, while it is up */
	NSString *_destination;
	NSProgressIndicator *_progress;
	NSTextField *_statusField;
	NSTextView *_reportView;
	NSString *_path;
	int _job;       /* id of the latest run */
	BOOL _running;
}

+ (instancetype)sharedController
{
	static CTDBVerifyWindowController *shared = nil;
	if(!shared) shared = [[CTDBVerifyWindowController alloc] init];
	return shared;
}

+ (BOOL)canVerifyPath:(NSString *)path
{
	BOOL isDir = NO;
	if(![[NSFileManager defaultManager] fileExistsAtPath:path isDirectory:&isDir]) return NO;
	return isDir || [[[path pathExtension] lowercaseString] isEqualToString:@"cue"];
}

- (instancetype)init
{
	NSWindow *window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 680, 520)
												   styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
															 NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
													 backing:NSBackingStoreBuffered
													   defer:YES];
	self = [super initWithWindow:window];
	if(!self) return nil;

	[window setTitle:@"CTDB Verify"];
	[window setReleasedWhenClosed:NO];
	[window setMinSize:NSMakeSize(480, 300)];
	[window setFrameAutosaveName:@"CTDBVerifyWindow"];

	CTDBDropView *content = [[CTDBDropView alloc] initWithFrame:NSMakeRect(0, 0, 680, 520)];
	content.controller = self;
	[content registerForDraggedTypes:@[NSPasteboardTypeFileURL]];
	[window setContentView:content];

	_pathField = [NSTextField labelWithString:@""];
	[_pathField setPlaceholderString:@"Drop a CUE file or a folder here, or click Choose…"];
	[_pathField setLineBreakMode:NSLineBreakByTruncatingMiddle];
	[_pathField setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow
										 forOrientation:NSLayoutConstraintOrientationHorizontal];
	/* The path takes the spare width, keeping the buttons at the right edge. */
	[_pathField setContentHuggingPriority:1 forOrientation:NSLayoutConstraintOrientationHorizontal];

	_chooseButton = [NSButton buttonWithTitle:@"Choose…" target:self action:@selector(choose:)];
	_actionButton = [NSButton buttonWithTitle:@"Verify" target:self action:@selector(verifyOrCancel:)];
	[_actionButton setKeyEquivalent:@"\r"];
	[_actionButton setEnabled:NO];
	_repairButton = [NSButton buttonWithTitle:@"Repair…" target:self action:@selector(repair:)];
	[_repairButton setEnabled:NO];
	_clearButton = [NSButton buttonWithTitle:@"Clear" target:self action:@selector(clear:)];
	[_clearButton setEnabled:NO];

	_progress = [[NSProgressIndicator alloc] init];
	[_progress setStyle:NSProgressIndicatorStyleBar];
	[_progress setIndeterminate:NO];
	[_progress setMinValue:0.0];
	[_progress setMaxValue:1.0];

	_statusField = [NSTextField labelWithString:@""];
	[_statusField setTextColor:[NSColor secondaryLabelColor]];
	[_statusField setLineBreakMode:NSLineBreakByTruncatingTail];
	/* Progress and status only show while something is running. */
	[_progress setHidden:YES];
	[_statusField setHidden:YES];

	NSScrollView *scroll = [NSTextView scrollableTextView];
	[scroll setBorderType:NSBezelBorder];
	_reportView = [scroll documentView];
	[_reportView setEditable:NO];
	[_reportView setFont:[NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular]];
	[_reportView setTextContainerInset:NSMakeSize(4, 6)];

	NSStackView *top = [NSStackView stackViewWithViews:@[_pathField, _chooseButton, _clearButton, _repairButton, _actionButton]];
	[top setSpacing:8];
	NSStackView *root = [NSStackView stackViewWithViews:@[top, _progress, _statusField, scroll]];
	[root setOrientation:NSUserInterfaceLayoutOrientationVertical];
	[root setAlignment:NSLayoutAttributeLeading];
	[root setSpacing:8];
	[root setEdgeInsets:NSEdgeInsetsMake(12, 12, 12, 12)];
	[root setTranslatesAutoresizingMaskIntoConstraints:NO];
	[content addSubview:root];
	[NSLayoutConstraint activateConstraints:@[
		[root.leadingAnchor constraintEqualToAnchor:content.leadingAnchor],
		[root.trailingAnchor constraintEqualToAnchor:content.trailingAnchor],
		[root.topAnchor constraintEqualToAnchor:content.topAnchor],
		[root.bottomAnchor constraintEqualToAnchor:content.bottomAnchor],
		[top.widthAnchor constraintEqualToAnchor:root.widthAnchor constant:-24],
		[_progress.widthAnchor constraintEqualToAnchor:root.widthAnchor constant:-24],
		[_statusField.widthAnchor constraintEqualToAnchor:root.widthAnchor constant:-24],
		[scroll.widthAnchor constraintEqualToAnchor:root.widthAnchor constant:-24],
	]];

	[window center];
	return self;
}

- (void)setPath:(NSString *)path
{
	_path = [path copy];
	[_pathField setStringValue:path ? path : @""];
	[_pathField setToolTip:path];
	[_actionButton setEnabled:(path != nil)];
	[_repairButton setEnabled:(path != nil && !_running)];
	[self updateClearButton];
}

- (void)updateClearButton
{
	[_clearButton setEnabled:(!_running && (_path != nil || [[_reportView string] length] > 0))];
}

- (void)setReport:(NSString *)text
{
	[_reportView setString:text];
	[self updateClearButton];
}

- (void)clear:(id)sender
{
	if(_running) return;
	[self setPath:nil];
	[self setReport:@""];
}

- (void)setRunning:(BOOL)running
{
	_running = running;
	[_actionButton setTitle:running ? @"Cancel" : @"Verify"];
	[_actionButton setKeyEquivalent:running ? @"\033" : @"\r"];
	[_chooseButton setEnabled:!running];
	[_repairButton setEnabled:(!running && _path != nil)];
	[_progress setDoubleValue:0.0];
	[_progress setHidden:!running];
	[_statusField setHidden:!running];
	[self updateClearButton];
}

- (void)choose:(id)sender
{
	NSOpenPanel *panel = [NSOpenPanel openPanel];
	[panel setCanChooseFiles:YES];
	[panel setCanChooseDirectories:YES];
	[panel setAllowsMultipleSelection:NO];
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
	[panel setAllowedFileTypes:@[@"cue"]];
#pragma clang diagnostic pop
	[panel setMessage:@"Choose a CUE file, or a folder containing a rip."];
	[panel beginSheetModalForWindow:[self window] completionHandler:^(NSModalResponse result) {
		if(result != NSModalResponseOK) return;
		[self verifyPath:[[panel URL] path] completion:nil];
	}];
}

- (void)verifyOrCancel:(id)sender
{
	if(_running) {
		[_statusField setStringValue:@"Cancelling…"];
		CTDBCancel(_job);
		CTDBRepairWriterCancel();
	}
	else if(_path) {
		[self verifyPath:_path completion:nil];
	}
}

- (void)handleDroppedPath:(NSString *)path
{
	if(_running) {
		NSBeep();
		return;
	}
	[self verifyPath:path completion:nil];
}

- (void)progress:(double)fraction status:(NSString *)status job:(int)job
{
	if(!_running || job != _job) return;
	[_progress setDoubleValue:fraction];
	[_statusField setStringValue:status];
}

- (void)repair:(id)sender
{
	if(_running || !_path) return;

	NSString *formatName = nil;
	NSString *problem = CTDBRepairOutputProblem(&formatName);
	if(problem) {
		NSAlert *alert = [[NSAlert alloc] init];
		[alert setAlertStyle:NSAlertStyleWarning];
		[alert setMessageText:@"Repair needs a lossless output format"];
		[alert setInformativeText:problem];
		[alert runModal];
		return;
	}

	NSString *destination = [self askForDestinationWithFormat:formatName];
	if(!destination) return;
	[self repairPath:_path outputDir:destination interactive:YES completion:nil];
}

/* Where the command line tool puts a repair: a "_repaired" folder beside the rip. */
- (NSString *)defaultDestination
{
	BOOL isDir = NO;
	[[NSFileManager defaultManager] fileExistsAtPath:_path isDirectory:&isDir];
	NSString *folder = isDir ? _path : [_path stringByDeletingLastPathComponent];
	return [folder stringByAppendingPathComponent:@"_repaired"];
}

- (void)showDestination:(NSString *)path
{
	_destination = [path copy];
	[_destinationField setStringValue:[path stringByAbbreviatingWithTildeInPath]];
	[_destinationField setToolTip:path];
}

- (void)chooseDestination:(id)sender
{
	NSOpenPanel *panel = [NSOpenPanel openPanel];
	[panel setCanChooseFiles:NO];
	[panel setCanChooseDirectories:YES];
	[panel setCanCreateDirectories:YES];
	[panel setAllowsMultipleSelection:NO];
	[panel setPrompt:@"Choose"];
	[panel setMessage:@"Choose the folder to save the repaired files in."];
	[panel setDirectoryURL:[NSURL fileURLWithPath:[_destination stringByDeletingLastPathComponent]]];
	if([panel runModal] == NSModalResponseOK) [self showDestination:[[panel URL] path]];
}

- (NSAlert *)repairDialogForPath:(NSString *)path
{
	[self setPath:path];
	NSString *formatName = nil;
	CTDBRepairOutputProblem(&formatName);
	return [self destinationAlertWithFormat:formatName];
}

/* Asks where to save the repair, offering the default. Returns nil if cancelled. */
- (NSString *)askForDestinationWithFormat:(NSString *)formatName
{
	NSAlert *alert = [self destinationAlertWithFormat:formatName];
	BOOL ok = ([alert runModal] == NSAlertFirstButtonReturn);
	NSString *destination = ok ? _destination : nil;
	_destinationField = nil;
	_destination = nil;
	return destination;
}

- (NSAlert *)destinationAlertWithFormat:(NSString *)formatName
{
	NSAlert *alert = [[NSAlert alloc] init];
	[alert setMessageText:@"Repair this rip?"];
	[alert setInformativeText:[NSString stringWithFormat:
		@"If CTDB can correct the errors, the repaired files are written as %@ (XLD's output format) to the folder below. The original files are not changed.",
		formatName ? formatName : @"the selected format"]];

	_destinationField = [NSTextField labelWithString:@""];
	[_destinationField setLineBreakMode:NSLineBreakByTruncatingMiddle];
	[_destinationField setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow
												forOrientation:NSLayoutConstraintOrientationHorizontal];
	[_destinationField setContentHuggingPriority:1 forOrientation:NSLayoutConstraintOrientationHorizontal];
	NSButton *change = [NSButton buttonWithTitle:@"Change…" target:self action:@selector(chooseDestination:)];
	NSStackView *row = [NSStackView stackViewWithViews:@[_destinationField, change]];
	[row setSpacing:8];
	[row setFrame:NSMakeRect(0, 0, 420, 28)];
	[row setTranslatesAutoresizingMaskIntoConstraints:YES];
	[alert setAccessoryView:row];
	[self showDestination:[self defaultDestination]];

	[alert addButtonWithTitle:@"Repair"];
	[alert addButtonWithTitle:@"Cancel"];
	return alert;
}

/* Asks which of several CTDB entries to repair with. Main thread. */
- (int)chooseEntryFromReport:(NSString *)report count:(int)count
{
	[self setReport:report];
	NSAlert *alert = [[NSAlert alloc] init];
	[alert setMessageText:@"Several CTDB entries can be used"];
	[alert setInformativeText:@"The entries are listed in the report behind this dialog. Choose the one to repair with."];
	NSPopUpButton *popup = [[NSPopUpButton alloc] initWithFrame:NSMakeRect(0, 0, 220, 26) pullsDown:NO];
	for(int i = 1; i <= count; i++) [popup addItemWithTitle:[NSString stringWithFormat:@"Entry #%d", i]];
	[alert setAccessoryView:popup];
	[alert addButtonWithTitle:@"Use Entry"];
	[alert addButtonWithTitle:@"Cancel"];
	if([alert runModal] != NSAlertFirstButtonReturn) return 0;
	return (int)[popup indexOfSelectedItem] + 1;
}

- (void)verifyPath:(NSString *)path completion:(void (^)(NSString *, NSString *))completion
{
	[self runOn:path completion:completion work:^char *(int job, char **err) {
		return CTDBVerify((char *)[path UTF8String], job, ProgressCallback, (void *)(intptr_t)job, err);
	}];
}

- (void)repairPath:(NSString *)path outputDir:(NSString *)outputDir interactive:(BOOL)interactive
		completion:(void (^)(NSString *, NSString *))completion
{
	__weak CTDBVerifyWindowController *weakSelf = self;
	[self runOn:path completion:completion work:^char *(int job, char **err) {
		CTDBRepairHost host;
		CTDBRepairHostInit(&host, ProgressCallback, (void *)(intptr_t)job,
			^BOOL(NSString *summary) {
				/* The destination and format were settled before starting. */
				[weakSelf progress:0.0 status:@"Writing the repaired files with XLD…" job:job];
				return YES;
			},
			interactive ? ^int(NSString *report, int count) {
				return [weakSelf chooseEntryFromReport:report count:count];
			} : nil);
		return CTDBRepair((char *)[path UTF8String], (char *)[outputDir UTF8String], job, &host, err);
	}];
}

/* Runs work (a blocking call into the core) for path on a background thread
   and shows its report. */
- (void)runOn:(NSString *)path completion:(void (^)(NSString *, NSString *))completion
		 work:(char *(^)(int job, char **err))work
{
	[self showWindow:nil];
	if(_running) {
		if(completion) completion(nil, @"Another verification or repair is still running.");
		return;
	}

	[self setPath:path];
	[self setRunning:YES];
	[self setReport:@""];
	[_statusField setStringValue:@"Starting…"];
	CTDBResetDecoderCache();

	int job = ++_job;
	dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
		char *err = NULL;
		char *report = work(job, &err);
		NSString *reportStr = report ? [NSString stringWithUTF8String:report] : @"";
		NSString *errStr = err ? [NSString stringWithUTF8String:err] : nil;
		free(report);
		free(err);
		dispatch_async(dispatch_get_main_queue(), ^{
			[self setRunning:NO];
			if(!errStr) {
				[self setReport:reportStr];
			}
			else if([errStr isEqualToString:@"cancelled"] || [errStr hasSuffix:@": cancelled"]) {
				[self setReport:[reportStr stringByAppendingString:@"Cancelled.\n"]];
			}
			else {
				/* As the command line tool prints it: the report so far, then the error. */
				[self setReport:[NSString stringWithFormat:@"%@Error: %@\n", reportStr, errStr]];
			}
			if(completion) completion(reportStr, errStr);
		});
	});
}

@end
