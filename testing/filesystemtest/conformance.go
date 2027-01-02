package filesystemtest

import (
	"testing"

	"go.saifmahmud.name/pkg/filesystem"
)

// conformanceCase is one case of the contract, run as a subtest under its name on a driver of its own.
type conformanceCase struct {
	name string
	run  func(s *subject)
}

// cases returns the contract [Conformance] checks, in the order it runs it.
func cases() []conformanceCase {
	return []conformanceCase{
		{"a driver works once its opening is over, and opens again", (*subject).opensAgain},
		{"names mean the same", (*subject).namesMeanTheSame},
		{"a file reads and seeks as io says", (*subject).readsAndSeeks},
		{"a file opens as its flags say", (*subject).opensAsFlagsSay},
		{"a file writes where it is", (*subject).writesWhereItIs},
		{"a file writes at an offset", (*subject).writesAtOffsets},
		{"a file is cut short and extended", (*subject).truncates},
		{"a file is synced", (*subject).syncs},
		{"a file copies between disks", (*subject).copiesBetweenDisks},
		{"a file works with every function of io", (*subject).worksWithIO},
		{"appending never overwrites", (*subject).appendingNeverOverwrites},
		{"a file's name can be given back", (*subject).nameCanBeGivenBack},
		{"what's missing is reported as missing", (*subject).missingIsReported},
		{"nothing is created without its parent", (*subject).nothingWithoutItsParent},
		{"nothing is created under a file", (*subject).nothingUnderAFile},
		{"only permissions count in a new file's mode", (*subject).onlyPermissionsCount},
		{"a mode is changed", (*subject).modeChanges},
		{"times are changed", (*subject).timesChange},
		{"owners are changed", (*subject).ownersChange},
		{"a failed write is never a success", (*subject).failedWriteIsReported},
		{"creating exclusively tells who was first", (*subject).createsExclusively},
		{"a directory isn't a file", (*subject).directoryIsNoFile},
		{"a tree is removed", (*subject).treeIsRemoved},
		{"doing it again changes nothing", (*subject).againChangesNothing},
		{"renaming moves a file", (*subject).renamingMoves},
		{"renaming replaces a file", (*subject).renamingReplaces},
		{"a file under a reader is replaced whole", (*subject).replacedUnderAReader},
		{"an open file outlives its name", (*subject).outlivesItsName},
		{"renaming refuses a directory's place", (*subject).renamingRefuses},
		{"renaming a directory moves all of it", (*subject).renamingMovesATree},
		{"listings are whole and in order", (*subject).listingsAreWhole},
		{"a directory holds many files", (*subject).holdsMany},
		{"a pattern finds names", (*subject).patternsFindNames},
		{"what's known of a file is as it was", (*subject).knownAsItWas},
		{"walking visits everything in order", (*subject).walksInOrder},
		{"links are never followed by accident", (*subject).linksAreNotFollowed},
		{"a disk is safe for concurrent use", (*subject).safeForConcurrentUse},
	}
}

// Conformance runs filesystem's [filesystem.Driver] contract against the drivers newDriver returns, as subtests of t, one
// per case, so a failure names the case it broke. Each runs the driver through a disk, as an app uses it:
//
//   - a driver works though the context it was opened with has ended, and can be opened again after it closed, on a context
//     that has ended too;
//   - a name means the same however it's written, and comes back from a listing and from Stat as it was given; one that would
//     match others if it were a pattern is listed, renamed and removed alone;
//   - a file reads, writes and seeks as io says, at offsets too, and every function of io that takes a reader or a writer,
//     and each that one of them makes, does with a file what it does with the same bytes in memory; calls at offsets may
//     come at once;
//   - a file opens as its flags say, on a name that's free and on a file that's there: O_RDONLY, O_WRONLY and O_RDWR, each
//     alone, with O_CREATE, and with O_CREATE and O_EXCL, and the two that write with O_TRUNC and O_APPEND too; one opened
//     only to read refuses a write, as one opened only to write does a read;
//   - a file copies to and from another disk, and an appended write goes to its end, whoever wrote there last;
//   - a file's name is the one it was opened by;
//   - what isn't there, a name under a file included, is reported as missing, and nothing is created without its parent;
//   - a new file's mode is its permissions, and stays when it's opened again; a mode, special bits included, a time and an
//     owner that are changed are what they're changed to, a directory's too;
//   - a write that failed, and a reader that did, is never a success;
//   - of several callers that create one name exclusively, one succeeds;
//   - a directory isn't read or written as a file, nor removed while it holds something, and a file isn't listed;
//   - removing a tree removes all of it and nothing else, and doing that again, or making a directory again, succeeds;
//   - renaming moves a file, or a directory with all in it, replaces a file with no moment at which neither is there, and
//     leaves a file that's open readable; what's renamed keeps its mode, what's in a directory too, and stays when it's
//     renamed to its own name;
//   - renaming a file over a directory, or a directory over a file, over one that holds something or into itself, fails and
//     changes nothing, with an error that doesn't match [fs.ErrNotExist] unless it's into itself; a directory over an empty
//     one may replace it or fail;
//   - a listing is whole and in order, of a directory that holds more than storage lists at a time too, one read in parts
//     gives no more at a time than it's asked for, and ends, and patterns and walks find what's there;
//   - what was told of a file doesn't change with it, and is the same from Stat and from a listing;
//   - a symbolic link is walked and removed as itself, one that leads nowhere too;
//   - many calls at once don't get in each other's way, nor do callers that make the same directory.
//
// Not every storage can write at an offset, or past the end of a file, cut a file short, extend one, append, sync, change
// modes, or their special bits, times and owners, or replace a file by renaming. Any of those may fail with an error
// matching [errors.ErrUnsupported], each apart from the others, and the output then says which isn't supported. Any other
// error fails the case, and so does one that's reported as done and wasn't.
//
// Links are checked when the driver's filesystem is an [afero.Linker], which makes them. On any other, and on one that
// answers that it can't, with an error matching [afero.ErrNoSymlink] or [errors.ErrUnsupported], the case is skipped, and
// the output says that links weren't checked.
//
// Whoever opens a file by name has to find what was written to it, and its new length, once the one it was written through
// is closed. What's found before that isn't checked, and nor is whether an open file follows what others do to it.
//
// Each subtest calls newDriver with its own [testing.T]. It must return a new driver each time, not opened, over an empty
// root that no other uses. The subtest closes it when it ends, whether it passed or failed.
//
// Each call to the driver, to its filesystem or to a file it opened has 5s to return. One that doesn't fails its case and
// is left behind, and the other cases still run. What a case does with many calls, such as reading a file to its end, has a
// minute, so a driver whose every call takes some milliseconds passes. Listing, renaming and removing a directory takes
// longer the more there is in it, so a single call that does any of those to the suite's largest has that minute too. A file,
// a copy, a listing or a walk that goes on past what the suite wrote, or keeps giving nothing, fails its case without waiting
// for either. Closing the disk has 5s of its own, and fails only for itself.
//
// Subtests run one after another, and finish before Conformance returns. Run the suite under the race detector.
//
// What only a driver's author can bring about is left to the driver's own tests: that closing ends a call that's waiting,
// that an Open that failed left nothing behind, that no link leads out of the root, what a failure of the storage looks
// like, and what two writes at the very same moment leave in a file they both append to.
func Conformance(t *testing.T, newDriver func(t *testing.T) filesystem.Driver) {
	t.Helper()

	for _, c := range cases() {
		t.Run(c.name, func(t *testing.T) { c.run(newSubject(t, newDriver(t))) })
	}
}
