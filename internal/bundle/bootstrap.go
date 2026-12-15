package bundle

import (
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
)

func bootstrap(path string) ([]File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if err := validateBootstrap(file); err != nil {
		return nil, fmt.Errorf("invalid bootstrap %q: %w", path, err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	return []File{{Path: "bootstrap", Data: data, Mode: 0755}}, nil
}

func validateBootstrap(file *os.File) error {
	binary, err := elf.NewFile(file)
	if err != nil {
		return fmt.Errorf("expected a Linux ELF executable: %w", err)
	}
	if binary.Machine != elf.EM_X86_64 || binary.Class != elf.ELFCLASS64 || (binary.Type != elf.ET_EXEC && binary.Type != elf.ET_DYN) {
		return errors.New("expected an x86_64 Linux executable")
	}
	for _, prog := range binary.Progs {
		if prog.Type == elf.PT_INTERP {
			return errors.New("Lambda bootstrap requires a statically linked binary")
		}
	}
	return nil
}
