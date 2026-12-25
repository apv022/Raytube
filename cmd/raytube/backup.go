package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/apv022/raytube"
)

// passphrase reads one from RAYTUBE_PASSPHRASE or the first line of standard input, never from an
// argument, which other users of the machine could see.
func passphrase(ask string) (string, error) {
	if p := os.Getenv("RAYTUBE_PASSPHRASE"); p != "" {
		return p, nil
	}
	fmt.Fprint(os.Stderr, ask)
	ln, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && ln == "" {
		return "", errors.New("no passphrase given")
	}
	return strings.TrimRight(ln, "\r\n"), nil
}

func backup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	data := fs.String("data", "", "data directory (required; stop RayTube first)")
	out := fs.String("out", "", "file to write (required; must not exist)")
	plain := fs.Bool("no-passphrase", false, "leave the backup readable to anyone who has the file (it holds the channel keys)")
	_ = fs.Parse(args)
	if *data == "" || *out == "" {
		return errors.New("--data and --out are required")
	}
	if _, err := os.Stat(*data + "/state.json"); err != nil {
		return errors.New("no RayTube library in --data")
	}
	lock, err := lockData(*data)
	if err != nil {
		return err
	}
	defer lock.Close()
	pass := ""
	if !*plain {
		if pass, err = passphrase("Passphrase for the backup (it is shown as you type): "); err != nil {
			return err
		}
		if len([]rune(pass)) < 10 {
			return errors.New("use a passphrase of 10 characters or more, or --no-passphrase")
		}
	}
	app, err := raytube.New(raytube.Config{Data: *data})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = app.WriteBackup(f, pass)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(*out)
		return err
	}
	fmt.Println("wrote", *out)
	return nil
}

func restore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	data := fs.String("data", "", "new data directory (required)")
	_ = fs.Parse(args)
	if *data == "" || fs.NArg() != 1 {
		return errors.New("usage: raytube restore --data NEW_DIR FILE")
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 24)
	n, _ := f.Read(head)
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	pass := ""
	if strings.HasPrefix(string(head[:n]), "raytube-backup-sealed") {
		if pass, err = passphrase("Passphrase of the backup (it is shown as you type): "); err != nil {
			return err
		}
	}
	info, err := raytube.RestoreDir(*data, f, pass)
	if err != nil {
		return err
	}
	fmt.Printf("restored %v channels and %v videos into %s\n", info["channels"], info["videos"], *data)
	fmt.Println("Stop the old node for good before you start this one: two nodes signing for the same channel confuse its followers.")
	return nil
}
