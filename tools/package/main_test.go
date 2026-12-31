package main

import (
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxCLILoaderCheck(t *testing.T) {
	// Minimal ELF64 program tables exercise the same parser as release packaging.
	for _, typ := range []elf.ProgType{elf.PT_LOAD, elf.PT_INTERP} {
		path := filepath.Join(t.TempDir(), "unic")
		h := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_X86_64), Version: 1, Ehsize: 64, Phoff: 64, Phentsize: 56, Phnum: 1}
		copy(h.Ident[:], elf.ELFMAG)
		h.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS64)
		h.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
		h.Ident[elf.EI_VERSION] = 1
		data, err := binary.Append(nil, binary.LittleEndian, h)
		if err != nil {
			t.Fatal(err)
		}
		data, err = binary.Append(data, binary.LittleEndian, elf.Prog64{Type: uint32(typ)})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err = checkStaticLinux(path); (err != nil) != (typ == elf.PT_INTERP) {
			t.Fatalf("%s: %v", typ, err)
		}
	}
}
