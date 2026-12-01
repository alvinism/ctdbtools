#import "CTDBRepairWriter.h"
#import "CTDBRepairDecoder.h"
#import "CTDBXLD.h"

static BOOL (^gConfirm)(NSString *) = nil;
static int (^gChoose)(NSString *, int) = nil;
static void *gProgressContext = NULL;
static NSArray *gRunningTasks = nil; /* main thread only */

static char *CopyError(NSString *message)
{
	return strdup([message UTF8String]);
}

static void OnMain(void (^block)(void))
{
	if([NSThread isMainThread]) block();
	else dispatch_sync(dispatch_get_main_queue(), block);
}

static NSString *FormatName(id encoder)
{
	if([[encoder class] respondsToSelector:@selector(pluginName)]) return [[encoder class] pluginName];
	return NSStringFromClass([encoder class]);
}

/* Why this encoder, with these settings, would not store the audio exactly; nil
   if it would. Only formats known to be lossless are accepted. */
static NSString *LossyProblem(id encoder, NSDictionary *config)
{
	static NSSet *lossless = nil;
	if(!lossless) lossless = [NSSet setWithObjects:@"XLDWavOutput", @"XLDAiffOutput", @"XLDPcmLEOutput", @"XLDPcmBEOutput",
							  @"XLDWave64Output", @"XLDFlacOutput", @"XLDAlacOutput", @"XLDWavpackOutput", nil];
	NSString *name = FormatName(encoder);
	NSString *fix = @"Choose a lossless output format in XLD's preferences (for example FLAC), then repair again.";
	if(![lossless containsObject:NSStringFromClass([encoder class])]) {
		return [NSString stringWithFormat:@"XLD's output format is %@, which is not lossless. A repair has to reproduce the disc exactly, so nothing was written. %@", name, fix];
	}
	if(![config isKindOfClass:[NSDictionary class]]) return nil;
	/* WavPack: any mode but the first is lossy (hybrid). */
	if([NSStringFromClass([encoder class]) isEqualToString:@"XLDWavpackOutput"] && [[config objectForKey:@"Mode"] intValue] != 0) {
		return [NSString stringWithFormat:@"XLD's %@ output is set to lossy mode. A repair has to reproduce the disc exactly, so nothing was written. %@", name, fix];
	}
	/* 0 means "same as the source" for both settings. */
	int rate = [[config objectForKey:@"Samplerate"] intValue];
	if(rate != 0 && rate != 44100) {
		return [NSString stringWithFormat:@"XLD's %@ output is set to convert the sample rate to %d Hz, which changes the audio. Set it to keep the original sample rate, then repair again.", name, rate];
	}
	int depth = [[config objectForKey:@"BitDepth"] intValue]; /* bytes or bits, depending on the encoder */
	if(depth == 1 || depth == 8) {
		return [NSString stringWithFormat:@"XLD's %@ output is set to 8-bit, which changes the audio. Set it to keep the original bit depth, then repair again.", name];
	}
	return nil;
}

/* The encoder selected in XLD's main window and its settings, taken the same
   way XLD does for its own tasks. Main thread only. */
static BOOL CurrentOutput(id task, id *encoder, NSDictionary **config, NSString **error)
{
	id controller = [NSApp delegate];
	if(![controller respondsToSelector:@selector(setOutputForTask:)]) {
		*error = @"This version of XLD is not supported (no output selection).";
		return NO;
	}
	[(id <CTDBXLDControllerMethods>)controller setOutputForTask:task];
	*encoder = CTDBXLDValue(task, @"encoder");
	*config = CTDBXLDValue(task, @"config");
	if(!*encoder) {
		*error = @"XLD's output format is set to several formats at once. Choose a single lossless output format in XLD's preferences, then repair again.";
		return NO;
	}
	NSString *problem = LossyProblem(*encoder, *config);
	if(problem) {
		*error = problem;
		return NO;
	}
	return YES;
}

static id NewTask(NSString **error)
{
	Class taskClass = NSClassFromString(@"XLDConverterTask");
	id queue = CTDBXLDValue([NSApp delegate], @"taskQueue");
	if(!taskClass || !NSClassFromString(@"XLDTrack") || ![queue respondsToSelector:@selector(addTask:)] ||
	   ![taskClass instancesRespondToSelector:@selector(initWithQueue:)]) {
		*error = @"This version of XLD is not supported (no conversion queue).";
		return nil;
	}
	return [(id <CTDBXLDConverterTaskMethods>)[taskClass alloc] initWithQueue:queue];
}

static int HostChoose(void *context, const char *report, int count)
{
	if(!gChoose) return 1;
	NSString *text = [NSString stringWithUTF8String:report];
	__block int choice = 0;
	OnMain(^{ choice = gChoose(text, count); });
	return choice;
}

static char *HostExtension(void *context, char **error)
{
	__block NSString *extension = nil;
	__block NSString *message = nil;
	OnMain(^{
		id task = NewTask(&message);
		if(!task) return;
		id encoder = nil;
		NSDictionary *config = nil;
		if(!CurrentOutput(task, &encoder, &config, &message)) return;
		id outputTask = config ? [(id <CTDBXLDOutputMethods>)encoder createTaskForOutputWithConfigurations:config]
							   : [(id <CTDBXLDOutputMethods>)encoder createTaskForOutput];
		extension = [(id <CTDBXLDOutputMethods>)outputTask extensionStr];
		if(![extension length]) message = @"XLD's output format has no file extension.";
	});
	if(message) {
		*error = CopyError(message);
		return NULL;
	}
	return strdup([[@"." stringByAppendingString:extension] UTF8String]);
}

/* YES while XLD's queue still holds the task (waiting or converting). */
static BOOL TaskIsQueued(id task)
{
	NSArray *tasks = CTDBXLDValue(CTDBXLDValue([NSApp delegate], @"taskQueue"), @"taskArr");
	return [tasks containsObject:task];
}

static int HostWrite(void *context, const CTDBRepairFile *files, int count, char **error)
{
	@autoreleasepool {
		NSMutableArray *sources = [NSMutableArray array];
		NSMutableArray *jobs = [NSMutableArray array];
		NSMutableArray *tasks = [NSMutableArray array];
		__block NSString *message = nil;

		OnMain(^{
			id controller = [NSApp delegate];
			id queue = CTDBXLDValue(controller, @"taskQueue");
			BOOL tagWritable = YES, embedImages = YES;
			id autoTagging = CTDBXLDValue(controller, @"o_autoTagging");
			id embedCoverArts = CTDBXLDValue(controller, @"o_embedCoverArts");
			if([autoTagging respondsToSelector:@selector(state)]) tagWritable = ([autoTagging state] == NSControlStateValueOn);
			if([embedCoverArts respondsToSelector:@selector(state)]) embedImages = ([embedCoverArts state] == NSControlStateValueOn);

			NSString *formatName = nil;
			for(int i = 0; i < count; i++) {
				const CTDBRepairFile *file = &files[i];
				NSString *source = [NSString stringWithUTF8String:file->source];
				NSString *output = [NSString stringWithUTF8String:file->output];

				/* Tags and length come from the source file itself. */
				id <CTDBXLDDecoderMethods> decoder = [CTDBXLDDecoderCenter() preferredDecoderForFile:source];
				if(!decoder || ![decoder openFile:(char *)file->source]) {
					[decoder closeFile];
					message = [NSString stringWithFormat:@"Cannot open %@.", source];
					return;
				}
				long long total = [decoder totalFrames];
				int rate = [decoder samplerate];
				id metadata = [decoder metadata];
				NSMutableDictionary *tags = [metadata isKindOfClass:[NSDictionary class]] ? [metadata mutableCopy] : [NSMutableDictionary dictionary];
				[decoder closeFile];
				if(total < file->length) {
					message = file->track
						? [NSString stringWithFormat:@"incomplete track %d: has %lld samples, expected %lld", file->track, total, file->length]
						: [NSString stringWithFormat:@"incomplete audio: has %lld samples, expected %lld", total, file->length];
					return;
				}
				if(file->count > 0 && file->positions[file->count - 1] >= file->length * 2) {
					message = @"not all corrections can be applied: some lie beyond the end of the audio";
					return;
				}

				id task = NewTask(&message);
				if(!task) return;
				id encoder = nil;
				NSDictionary *config = nil;
				if(!CurrentOutput(task, &encoder, &config, &message)) return;
				if(!formatName) formatName = FormatName(encoder);

				id <CTDBXLDTrackMethods> track = [[NSClassFromString(@"XLDTrack") alloc] init];
				[track setSeconds:(int)(file->length / (rate > 0 ? rate : 44100))];
				[track setDesiredFileName:[[output lastPathComponent] stringByDeletingPathExtension]];
				[track setMetadata:tags];

				id <CTDBXLDConverterTaskMethods> t = task;
				[t setIndex:0];
				[t setTotalFrame:file->length];
				[t setDecoderClass:[XLDCTDBRepairDecoder class]];
				[t setInputPath:source];
				[t setOutputDir:[output stringByDeletingLastPathComponent]];
				[t setProcessOfExistingFiles:2]; /* overwrite: the core already checked nothing is there */
				[t setTagWritable:tagWritable];
				[t setEmbedImages:embedImages];
				[t setTrack:track];

				[sources addObject:source];
				[jobs addObject:[[CTDBRepairJob alloc] initWithPositions:file->positions magnitudes:file->magnitudes count:file->count]];
				[tasks addObject:task];
			}

			if(gConfirm) {
				NSString *folder = [[NSString stringWithUTF8String:files[0].output] stringByDeletingLastPathComponent];
				NSString *summary = [NSString stringWithFormat:@"%d file%s will be written as %@ to:\n%@\n\nThe original files are not changed.",
									 count, count == 1 ? "" : "s", formatName ? formatName : @"the selected format", folder];
				if(!gConfirm(summary)) {
					message = @"cancelled";
					return;
				}
			}

			for(NSUInteger i = 0; i < [tasks count]; i++) {
				[XLDCTDBRepairDecoder registerJob:[jobs objectAtIndex:i] forPath:[sources objectAtIndex:i]];
			}
			gRunningTasks = [tasks copy];
			for(id task in tasks) [(id <CTDBXLDQueueMethods>)queue addTask:task];
		});

		if(!message) {
			/* XLD runs the tasks on its own threads; wait until its queue has let go of them all. */
			__block BOOL busy = YES;
			while(busy) {
				usleep(200 * 1000);
				OnMain(^{
					busy = NO;
					for(id task in tasks) {
						if(TaskIsQueued(task)) busy = YES;
					}
				});
			}

			NSFileManager *fm = [NSFileManager defaultManager];
			for(int i = 0; i < count && !message; i++) {
				CTDBRepairJob *job = [jobs objectAtIndex:i];
				NSString *output = [NSString stringWithUTF8String:files[i].output];
				NSDictionary *attributes = [fm attributesOfItemAtPath:output error:NULL];
				if(!attributes || [attributes fileSize] == 0 || [job frames] < files[i].length) {
					message = [NSString stringWithFormat:@"%@ was not written (the XLD task failed or was cancelled).", [output lastPathComponent]];
				}
				else if([job applied] != [job count]) {
					message = [NSString stringWithFormat:@"not all corrections were applied to %@: %d of %d", [output lastPathComponent], [job applied], [job count]];
				}
			}
		}

		OnMain(^{
			for(NSString *source in sources) [XLDCTDBRepairDecoder unregisterPath:source];
			gRunningTasks = nil;
		});

		if(message) {
			*error = CopyError(message);
			return 1;
		}
		return 0;
	}
}

void CTDBRepairHostInit(CTDBRepairHost *host, CTDBProgressFunc progress, void *progressContext,
						BOOL (^confirm)(NSString *), int (^choose)(NSString *, int))
{
	gConfirm = [confirm copy];
	gChoose = [choose copy];
	gProgressContext = progressContext;
	host->context = progressContext;
	host->progress = progress;
	host->choose = HostChoose;
	host->extension = HostExtension;
	host->write = HostWrite;
}

NSString *CTDBRepairOutputProblem(NSString **formatName)
{
	NSString *problem = nil;
	id task = NewTask(&problem);
	if(!task) return problem;
	id encoder = nil;
	NSDictionary *config = nil;
	BOOL ok = CurrentOutput(task, &encoder, &config, &problem);
	if(formatName && encoder) *formatName = FormatName(encoder);
	return ok ? nil : problem;
}

void CTDBRepairWriterCancel(void)
{
	for(id task in gRunningTasks) {
		if(TaskIsQueued(task)) [(id <CTDBXLDConverterTaskMethods>)task stopConvert:nil];
	}
}
