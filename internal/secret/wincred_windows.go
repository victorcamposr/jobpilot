//go:build windows

package secret

import (
	"errors"
	"fmt"
	"strings"

	"github.com/danieljoos/wincred"
)

// WinCred is the Windows Credential Manager: one generic credential per
// site, target "jobpilot/<site>", kept for the local machine user.
type WinCred struct{}

func platformStore() Store { return WinCred{} }

func (WinCred) Name() string { return "Windows Credential Manager" }

func (WinCred) Get(site string) (Credential, error) {
	if err := ValidSite(site); err != nil {
		return Credential{}, err
	}
	c, err := wincred.GetGenericCredential(Target(site))
	if err != nil {
		if errors.Is(err, wincred.ErrElementNotFound) {
			return Credential{}, fmt.Errorf("%s: %w", site, ErrNotFound)
		}
		return Credential{}, fmt.Errorf("%s: read the credential: %w", site, err)
	}
	return Credential{Site: site, User: c.UserName, Password: DecodeBlob(c.CredentialBlob)}, nil
}

func (WinCred) Set(c Credential) error {
	if err := check(c); err != nil {
		return err
	}
	g := wincred.NewGenericCredential(Target(c.Site))
	g.UserName = c.User
	g.CredentialBlob = EncodeBlob(c.Password)
	g.Persist = wincred.PersistLocalMachine
	g.Comment = "jobpilot sign-in"
	if err := g.Write(); err != nil {
		return fmt.Errorf("%s: write the credential: %w", c.Site, err)
	}
	return nil
}

func (WinCred) Delete(site string) error {
	if err := ValidSite(site); err != nil {
		return err
	}
	c, err := wincred.GetGenericCredential(Target(site))
	if err != nil {
		if errors.Is(err, wincred.ErrElementNotFound) {
			return fmt.Errorf("%s: %w", site, ErrNotFound)
		}
		return err
	}
	return c.Delete()
}

func (WinCred) List() ([]Credential, error) {
	all, err := wincred.FilteredList(TargetPrefix + "*")
	if err != nil {
		if errors.Is(err, wincred.ErrElementNotFound) {
			return nil, nil
		}
		return nil, err
	}
	var out []Credential
	for _, c := range all {
		site := strings.TrimPrefix(c.TargetName, TargetPrefix)
		if ValidSite(site) != nil {
			continue
		}
		out = append(out, Credential{Site: site, User: c.UserName})
	}
	sortCreds(out)
	return out, nil
}
