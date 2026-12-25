// sign-update prints the updater signature of a release archive: sign-update <updater.key> <archive>.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/tinwritescode/ugrammar/internal/minisign"
	"github.com/tinwritescode/ugrammar/internal/update"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sign-update:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: sign-update <updater.key> <archive>")
	}
	file, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	key, err := minisign.ParseSecretKey(string(file), "") // the updater key has no password
	if err != nil {
		return err
	}
	archive, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	signature := key.Sign(archive, fmt.Sprintf("timestamp:%d\tfile:%s", time.Now().Unix(), filepath.Base(args[1])))
	if err := update.Key().Verify(archive, signature); err != nil {
		return fmt.Errorf("installed copies would refuse this: %w", err)
	}
	fmt.Println(signature)
	return nil
}
