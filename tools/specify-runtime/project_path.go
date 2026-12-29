package main

import (
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"os"
)

func secureProjectPath(projectRoot, relative string) (string, error) {
	return rt.SecureProjectPath(projectRoot, relative)
}

func secureProjectReadFile(projectRoot, relative string) ([]byte, error) {
	target, err := secureProjectPath(projectRoot, relative)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(target)
}
