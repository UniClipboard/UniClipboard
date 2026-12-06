//go:build unic_e2e

package nativeboard

import (
	"errors"
	"strings"

	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/sourceapp"
)

// NamedForE2E targets a private pasteboard in an isolated process test.
func NamedForE2E(name string) (*Board, error) {
	if !strings.HasPrefix(name, "org.uniclipboard.e2e.") {
		return nil, errors.New("invalid test pasteboard name")
	}
	b, err := New()
	if err == nil {
		b.name = name
	}
	return b, err
}

// CaptureSourceForE2E writes a known source marker to a private pasteboard
// and runs the same source capture used by the macOS clipboard adapter.
func (b *Board) CaptureSourceForE2E(identifier string) (source *sourceapp.Application, err error) {
	if b.name == "" || identifier == "" {
		return nil, errors.New("source capture fixture requires a named pasteboard and a marker")
	}
	err = b.use(func(board objc.ID) error {
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		if !objc.Send[bool](item, objc.RegisterName("setString:forType:"), nsString(identifier), nsString("org.nspasteboard.source")) {
			return errors.New("could not set the source marker")
		}
		items := send(objc.ID(objc.GetClass("NSArray")), "arrayWithObject:", item)
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			return errors.New("could not write the source marker")
		}
		_, source = pasteboardSource(board)
		return nil
	})
	return
}

// ReleaseForE2E removes the named pasteboard after all fixture processes exit.
func (b *Board) ReleaseForE2E() error {
	if b.name == "" {
		return errors.New("refusing to release the system pasteboard")
	}
	return b.use(func(board objc.ID) error {
		send(board, "releaseGlobally")
		return nil
	})
}

// WriteConcealedTextForE2E uses the macOS password-copy format on a named pasteboard.
func (b *Board) WriteConcealedTextForE2E(text string) error {
	if b.name == "" {
		return errors.New("refusing to write to the system pasteboard")
	}
	return b.use(func(board objc.ID) error {
		items := send(objc.ID(objc.GetClass("NSArray")), "arrayWithObject:", nsString(text))
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			return errors.New("could not write concealed text")
		}
		if !objc.Send[bool](board, objc.RegisterName("setString:forType:"), nsString(""), nsString("org.nspasteboard.ConcealedType")) {
			return errors.New("could not write the concealment marker")
		}
		return nil
	})
}

// WriteFileReferencesForE2E writes Finder-style file reference URLs to a private test pasteboard.
func (b *Board) WriteFileReferencesForE2E(paths ...string) error {
	if b.name == "" {
		return errors.New("refusing to write to the system pasteboard")
	}
	return b.use(func(board objc.ID) error {
		items := send(objc.ID(objc.GetClass("NSMutableArray")), "array")
		for _, path := range paths {
			u := send(objc.ID(objc.GetClass("NSURL")), "fileURLWithPath:", nsString(path))
			ref := send(u, "fileReferenceURL")
			if ref == 0 {
				return errors.New("could not build file reference URL")
			}
			item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
			defer send(item, "release")
			send(item, "setString:forType:", send(ref, "absoluteString"), nsString("public.file-url"))
			send(items, "addObject:", item)
		}
		send(board, "clearContents")
		if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), items) {
			return errors.New("could not write file reference pasteboard")
		}
		return nil
	})
}
