package sshd

import (
	"strings"
	"testing"
	"time"

	"kodbox/internal/core"
)

func TestGitHubWatch(t *testing.T) {
	b, gh := githubBBS(t)
	bo, key := b.member("Bo")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureGitHub, true)
	p, err := b.core.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.core.SetGitHubToken(bo.ID, "tok-bo", core.GitHubIdentity{Login: "bo-gh", UserID: 101}); err != nil {
		t.Fatal(err)
	}
	if err := b.core.ConnectGitHub(bo.ID, p.ID, "bo/hej"); err != nil {
		t.Fatal(err)
	}
	gh.Commit(t, "bo/hej", "main", "gammal.txt", "x\n")

	history := func() []core.Message {
		t.Helper()
		list, err := b.core.History(bo.ID, p.ChannelID, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	wait := func(n int) []core.Message {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if list := history(); len(list) >= n {
				return list
			}
		}
		t.Fatalf("fick inte %d rader: %+v", n, history())
		return nil
	}

	tm := b.dial("x", key, 100, 30)
	tm.expect("[P] Projekt")
	tm.press("p")
	tm.expect("Enter öppna")
	tm.press("\r")
	tm.expect("[G] GitHub")
	tm.press("g")
	tm.expect("Bevakning: av")
	tm.press("b")
	tm.expect("Bevakningen är på")
	tm.expect("[B] Sluta bevaka")
	tm.show("Bevakning")

	// Det som redan fanns skrivs inte. Det som kommer sedan skrivs en gång.
	tip := gh.Commit(t, "bo/hej", "main", "ny.txt", "x\n")
	list := wait(1)
	time.Sleep(600 * time.Millisecond) // några rundor till
	if list = history(); len(list) != 1 || list[0].Body != "1 ny commit på main" || !strings.Contains(list[0].Detail, tip[:7]+" Ändrade ny.txt · Github") {
		t.Fatalf("raden: %+v", list)
	}
	if refs, _ := b.repos.Refs(p.ID); refs["main"] != tip {
		t.Fatalf("koden hämtades inte: %v", refs)
	}
	tm.press("\x1b")
	tm.expect("[F] Filer")
	tm.press("\x1b")
	tm.expect("Enter öppna")
	tm.press("\x1b")
	tm.expect("[github] 1 ny commit på main")
	tm.show("Huvudmenyn")
	tm.press("c")
	tm.press("\t")
	tm.expect("Ändrade ny.txt")
	tm.show("Chatten")

	// Utan token: felet sägs en gång, och en ny token får igång den.
	if err := b.core.DeleteSecret(bo.ID, core.SecretGitHub); err != nil {
		t.Fatal(err)
	}
	if list = wait(2); !strings.HasPrefix(list[1].Body, "bevakningen fungerar inte: ") {
		t.Fatalf("felet: %+v", list[1])
	}
	time.Sleep(600 * time.Millisecond)
	if err := b.core.SetGitHubToken(bo.ID, "tok-bo", core.GitHubIdentity{Login: "bo-gh", UserID: 101}); err != nil {
		t.Fatal(err)
	}
	gh.Commit(t, "bo/hej", "main", "igen.txt", "x\n")
	if list = wait(3); len(list) != 3 || !strings.Contains(list[2].Detail, "igen.txt") {
		t.Fatalf("efter ny token: %+v", list)
	}

	// Av: tyst igen.
	if err := b.core.SetGitHubWatch(bo.ID, p.ID, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	gh.Commit(t, "bo/hej", "main", "tyst.txt", "x\n")
	time.Sleep(600 * time.Millisecond)
	if list = history(); len(list) != 3 {
		t.Fatalf("skrev fast den är av: %+v", list[3:])
	}
}
