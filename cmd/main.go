/*
Copyright © 2022 Alexander Block <ablock84@gmail.com>

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
package main

import (
	"fmt"
	"os"

	"github.com/kluctl/kluctl/v2/cmd/kluctl/commands"
	"github.com/kluctl/kluctl/v2/internal/gitwrapper"
	version2 "github.com/kluctl/kluctl/v2/pkg/version"
)

var version = "0.0.0"

func main() {
	os.Exit(run())
}

func run() int {
	if code, handled := gitwrapper.Dispatch(os.Args); handled {
		return code
	}
	cleanup, err := gitwrapper.Install()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to install Git wrapper: %v\n", err)
		return 1
	}
	defer cleanup()

	version2.SetVersion(version)
	return commands.Main()
}
