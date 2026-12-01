/* Types shared between the Go bridge and the XLD plugin. */
#ifndef CTDBBRIDGE_H
#define CTDBBRIDGE_H

/* Audio decoding supplied by the host (XLD). All functions may be called from
   any thread, but never concurrently for the same handle. */
typedef struct CTDBDecoder {
	/* Fills in the format of the file at path. Returns 0 on success.
	   bitsPerSample is the width the file declares; effectiveBits is the width
	   its first two seconds actually use (16 for 16-bit audio stored in a
	   24-bit file). */
	int (*info)(const char *path, int *sampleRate, int *bitsPerSample, int *effectiveBits, int *channels, long long *frames);
	/* Opens the file for decoding from its start. Returns NULL on failure. */
	void *(*open)(const char *path);
	/* Decodes up to `frames` stereo frames as interleaved 16-bit samples.
	   Returns the number of frames written, 0 at end of file, <0 on error. */
	int (*read)(void *handle, short *buffer, int frames);
	void (*close)(void *handle);
} CTDBDecoder;

/* fraction is 0..1; status is only valid during the call. */
typedef void (*CTDBProgressFunc)(void *context, double fraction, const char *status);

/* One repaired file for the host to write: the audio of `source` with the
   corrections applied, encoded to `output`. A correction XORs `magnitudes[i]`
   into the 16-bit sample word `positions[i]`, counted from the start of the
   file (two words per stereo frame: left, right). Positions are ascending. */
typedef struct CTDBRepairFile {
	int track;              /* 1-based track number, 0 for a disc image */
	const char *source;
	const char *output;
	long long length;       /* expected length in stereo frames */
	int count;
	const int *positions;
	const unsigned short *magnitudes;
} CTDBRepairFile;

/* What the host provides for a repair. Functions are called on the thread
   that called CTDBRepair, and may block. Error strings are malloc'd. */
typedef struct CTDBRepairHost {
	void *context;
	CTDBProgressFunc progress; /* may be NULL */
	/* Several CTDB entries could be used; `report` lists them, numbered
	   1..count. Returns the chosen number, or 0 to give up. */
	int (*choose)(void *context, const char *report, int count);
	/* Returns the malloc'd extension of the files the host will write, with
	   the dot (".flac"), or NULL with *error set. */
	char *(*extension)(void *context, char **error);
	/* Writes all files. Returns 0 on success, else non-zero with *error set. */
	int (*write)(void *context, const CTDBRepairFile *files, int count, char **error);
} CTDBRepairHost;

#endif
