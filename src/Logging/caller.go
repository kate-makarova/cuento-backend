package Logging

import (
	"runtime"
	"strconv"
	"strings"
)

// sourceRoot is the path prefix stripped from this module's file names, so they read
// src/Controllers/post.go whether the binary was built with absolute paths or -trimpath.
var sourceRoot = func() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}
	return strings.TrimSuffix(file, "src/Logging/caller.go")
}()

const maxTraceFrames = 32

// Caller returns "file:line" and the function name of the frame skip levels up, counted like
// runtime.Caller: 0 is Caller itself, 1 the function calling it.
func Caller(skip int) (file, function string) {
	pc, path, line, ok := runtime.Caller(skip)
	if !ok {
		return "", ""
	}
	return shortFile(path) + ":" + strconv.Itoa(line), shortFunction(runtime.FuncForPC(pc).Name())
}

// Trace returns the stack from the frame skip levels up (counted like Caller) to the bottom,
// one "function (file:line)" per line, without Go runtime frames.
func Trace(skip int) string {
	return formatFrames(stack(skip + 1))
}

// PanicSite returns the file, function and trace of the frame that panicked. Call it from the
// deferred function that recovered the panic.
func PanicSite() (file, function, trace string) {
	frames := stack(1)
	// Frames up to and including runtime.gopanic belong to the recovery machinery.
	for i, frame := range frames {
		if frame.Function == "runtime.gopanic" {
			frames = frames[i+1:]
			break
		}
	}
	frames = withoutRuntime(frames)
	if len(frames) == 0 {
		return "", "", ""
	}
	return shortFile(frames[0].File) + ":" + strconv.Itoa(frames[0].Line), shortFunction(frames[0].Function), formatFrames(frames)
}

// stack returns the frames from skip levels up: 0 is stack itself, 1 its caller.
func stack(skip int) []runtime.Frame {
	pcs := make([]uintptr, maxTraceFrames)
	n := runtime.Callers(skip+1, pcs)
	iter := runtime.CallersFrames(pcs[:n])
	var frames []runtime.Frame
	for {
		frame, more := iter.Next()
		frames = append(frames, frame)
		if !more {
			return frames
		}
	}
}

func withoutRuntime(frames []runtime.Frame) []runtime.Frame {
	kept := frames[:0:0]
	for _, frame := range frames {
		if frame.Function != "" && !strings.HasPrefix(frame.Function, "runtime.") {
			kept = append(kept, frame)
		}
	}
	return kept
}

func formatFrames(frames []runtime.Frame) string {
	lines := make([]string, 0, len(frames))
	for _, frame := range withoutRuntime(frames) {
		lines = append(lines, shortFunction(frame.Function)+" ("+shortFile(frame.File)+":"+strconv.Itoa(frame.Line)+")")
	}
	return strings.Join(lines, "\n")
}

// shortFile trims this module's root, or the module cache prefix of a dependency.
func shortFile(path string) string {
	if sourceRoot != "" && strings.HasPrefix(path, sourceRoot) {
		return strings.TrimPrefix(path, sourceRoot)
	}
	if i := strings.Index(path, "/pkg/mod/"); i >= 0 {
		return path[i+len("/pkg/mod/"):]
	}
	return path
}

// shortFunction drops the import path: cuento-backend/src/Controllers.CreatePost becomes
// Controllers.CreatePost.
func shortFunction(name string) string {
	return name[strings.LastIndex(name, "/")+1:]
}
