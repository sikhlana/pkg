package sshfilesystem

import (
	"errors"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// Config is a disk's section for the sftp driver, under sftp in the disk's entry. [New] checks it, so the app's driver
// sections mark it validate:"-". The server decides the mode of a new file or directory: the one a caller gives isn't
// sent.
type Config struct {
	// Root is the directory on the server the disk's files are in. It has to be there as the app starts, and is never
	// created. One with no leading slash is relative to the directory the server starts the user in. Required.
	Root string `mapstructure:"root"`

	// Client is where the disk connects, as whom, and which servers it trusts, as sshclient takes it.
	Client sshclient.Config `mapstructure:"client"`
}

// Validate returns every problem, joined, each under its key: a missing root, as a required tag reports it, and the
// client's own.
func (c Config) Validate() error {
	var root error

	if c.Root == "" {
		root = &configvalidator.Error{Key: "root", Err: &configvalidator.RuleError{Tag: "required"}}
	}

	return errors.Join(root, configvalidator.ValidateField(&c, &c.Client))
}
