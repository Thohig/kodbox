package core

import (
	"errors"
	"slices"
	"testing"
)

func (f *fixture) project(owner Account, name string) Project {
	f.t.Helper()
	p, err := f.CreateProject(owner.ID, name, "")
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func expectErr(t *testing.T, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("%s: fick %v, väntade %v", what, got, want)
	}
}

func TestFeaturesPerAccount(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")

	// Projekt är på från början, GitHub och e-post av.
	list, err := f.Features(åsa.ID, åsa.ID)
	if err != nil {
		t.Fatal(err)
	}
	on := map[Feature]bool{}
	for _, info := range list {
		on[info.Feature] = info.Enabled
	}
	if !on[FeatureProjects] || on[FeatureGitHub] || on[FeatureMail] || !on[FeatureDoors] || on[FeatureRun] || on[FeatureUpload] || !on[FeatureTower] || !on[FeatureBoard] || len(on) != 8 {
		t.Fatalf("standardvärden: %+v", on)
	}

	// Bara sysop får ändra, och ingen medlem får se någon annans.
	bo, _ := f.member("Bo")
	expectErr(t, "medlem ändrar", f.SetFeature(åsa.ID, åsa.ID, FeatureMail, true), ErrForbidden)
	_, err = f.Features(åsa.ID, bo.ID)
	expectErr(t, "medlem tittar på annan", err, ErrForbidden)
	expectErr(t, "okänd funktion", f.SetFeature(f.sysop.ID, åsa.ID, "hittepå", true), ErrNotFound)

	if err := f.SetFeature(f.sysop.ID, åsa.ID, FeatureMail, true); err != nil {
		t.Fatal(err)
	}
	if !f.Can(åsa.ID, FeatureMail) || f.Can(bo.ID, FeatureMail) {
		t.Fatal("e-post ska vara på för Åsa och av för Bo")
	}
	if !slices.Equal(f.rec.changed, []int64{åsa.ID}) {
		t.Fatalf("Åsas sessioner fick inte veta: %v", f.rec.changed)
	}
	log, _ := f.AuditLog(f.sysop.ID, 1)
	if len(log) != 1 || log[0].Action != "feature.on" || log[0].Target != "Åsa" || log[0].Detail != "mail" {
		t.Fatalf("loggen: %+v", log)
	}

	// Av betyder av i logiken, inte bara i menyn.
	if err := f.SetFeature(f.sysop.ID, åsa.ID, FeatureProjects, false); err != nil {
		t.Fatal(err)
	}
	_, err = f.CreateProject(åsa.ID, "hemligt", "")
	expectErr(t, "skapa projekt utan funktionen", err, ErrFeatureOff)
	_, err = f.Projects(åsa.ID)
	expectErr(t, "lista projekt utan funktionen", err, ErrFeatureOff)
}

func TestCreateProject(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")

	p, err := f.CreateProject(åsa.ID, " Kodbox ", "En BBS\x1b[31m")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "kodbox" || p.Description != "En BBS[31m" || p.Role != ProjectOwner || p.ChannelID == 0 {
		t.Fatalf("projektet: %+v", p)
	}
	if !f.rec.repos[p.ID] {
		t.Fatal("inget arkiv skapades")
	}

	for _, bad := range []string{"a", "-fel", "_fel", "med mellanslag", "åäö", "a/b", "../x", "x.git", "ettnamnsomärlängreäntrettiotvåtecken"} {
		if _, err := f.CreateProject(åsa.ID, bad, ""); !errors.Is(err, ErrBadProjectName) {
			t.Errorf("namnet %q: %v", bad, err)
		}
	}
	_, err = f.CreateProject(åsa.ID, "KODBOX", "")
	expectErr(t, "samma namn", err, ErrNameTaken)
	_, err = f.CreateProject(åsa.ID, "allmänt", "")
	expectErr(t, "ogiltigt som projektnamn", err, ErrBadProjectName)
	if _, err := f.CreateChannel(f.sysop.ID, "kodbox", ""); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("en kanal fick samma namn som ett projekt: %v", err)
	}
	if _, err := f.CreateChannel(f.sysop.ID, "prat", ""); err != nil {
		t.Fatal(err)
	}
	_, err = f.CreateProject(åsa.ID, "prat", "")
	expectErr(t, "samma namn som en kanal", err, ErrNameTaken)

	// Gränsen per konto är 3 i testerna.
	f.project(åsa, "andra")
	f.project(åsa, "tredje")
	_, err = f.CreateProject(åsa.ID, "fjarde", "")
	expectErr(t, "för många projekt", err, ErrProjectLimit)

	// Går arkivet inte att skapa blir det inget projekt alls.
	bo, _ := f.member("Bo")
	f.rec.repoError = errors.New("disken är full")
	if _, err := f.CreateProject(bo.ID, "trasigt", ""); err == nil {
		t.Fatal("väntade fel")
	}
	f.rec.repoError = nil
	if list, _ := f.Projects(bo.ID); len(list) != 0 {
		t.Fatalf("ett halvt projekt blev kvar: %+v", list)
	}
}

func TestProjectsAreInvisibleToOutsiders(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	bo, _ := f.member("Bo")
	p := f.project(åsa, "hemligt")
	m := f.post(åsa, p.ChannelID, "bara för oss")

	// Bo är inte medlem, och sysop är det inte heller.
	for _, outsider := range []Account{bo, f.sysop} {
		_, err := f.Project(outsider.ID, p.ID)
		expectErr(t, "Project", err, ErrNotFound)
		_, err = f.ProjectByName(outsider.ID, "hemligt")
		expectErr(t, "ProjectByName", err, ErrNotFound)
		_, err = f.GitAccess(outsider.ID, "hemligt", false)
		expectErr(t, "GitAccess", err, ErrNotFound)
		_, err = f.ProjectMembers(outsider.ID, p.ID)
		expectErr(t, "ProjectMembers", err, ErrNotFound)
		_, err = f.ProjectEvents(outsider.ID, p.ID, 10)
		expectErr(t, "ProjectEvents", err, ErrNotFound)
		_, err = f.RecordPush(outsider.ID, p.ID, "main", 1, "x")
		expectErr(t, "RecordPush", err, ErrNotFound)
		expectErr(t, "AddProjectMember", f.AddProjectMember(outsider.ID, p.ID, "Bo", ProjectRead), ErrNotFound)

		// Kanalen finns inte heller för dem.
		_, err = f.History(outsider.ID, p.ChannelID, 0, 10)
		expectErr(t, "History", err, ErrNotFound)
		_, err = f.Post(outsider.ID, p.ChannelID, "hej")
		expectErr(t, "Post", err, ErrNotFound)
		expectErr(t, "MarkRead", f.MarkRead(outsider.ID, p.ChannelID, m.ID), ErrNotFound)
		_, err = f.ChannelAudience(outsider.ID, p.ChannelID)
		expectErr(t, "ChannelAudience", err, ErrNotFound)
		if f.CanModerate(outsider.ID, p.ChannelID) {
			t.Fatal("en utomstående får moderera projektets kanal")
		}
		chans, _ := f.Channels(outsider.ID)
		for _, ch := range chans {
			if ch.ID == p.ChannelID {
				t.Fatal("kanalen syns i listan")
			}
		}
		if news, _ := f.SinceLast(outsider.ID, 5); len(news) != 0 {
			t.Fatalf("Sedan sist läcker: %+v", news)
		}
		if list, _ := f.Projects(outsider.ID); len(list) != 0 {
			t.Fatalf("projektet syns i listan: %+v", list)
		}
	}
	// Sysop får inte ta bort en rad i projektets kanal, och svaret
	// avslöjar inte att raden finns.
	expectErr(t, "sysop tar bort rad i projekt", f.DeleteMessage(f.sysop.ID, m.ID), ErrNotFound)
	expectErr(t, "medlem tar bort rad i projekt", f.DeleteMessage(bo.ID, m.ID), ErrNotFound)

	// Raden gick bara ut till medlemmarna.
	if last := f.rec.audiences[len(f.rec.audiences)-1]; !slices.Equal(last, []int64{åsa.ID}) {
		t.Fatalf("raden gick ut till %v", last)
	}

	// Sysop ser att projektet finns och kan ta bort det. Det loggas.
	all, err := f.AllProjects(f.sysop.ID)
	if err != nil || len(all) != 1 || all[0].Name != "hemligt" || all[0].Owner != "Åsa" || all[0].Members != 1 {
		t.Fatalf("AllProjects: %+v, %v", all, err)
	}
	_, err = f.AllProjects(bo.ID)
	expectErr(t, "medlem listar alla projekt", err, ErrForbidden)
	expectErr(t, "medlem tar bort annans projekt", f.DeleteProject(bo.ID, p.ID), ErrNotFound)
	if err := f.DeleteProject(f.sysop.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if f.rec.repos[p.ID] {
		t.Fatal("arkivet blev kvar")
	}
	if list, _ := f.Projects(åsa.ID); len(list) != 0 {
		t.Fatal("projektet blev kvar")
	}
	if chans, _ := f.Channels(åsa.ID); len(chans) != 1 {
		t.Fatalf("kanalen blev kvar: %+v", chans)
	}
	log, _ := f.AuditLog(f.sysop.ID, 1)
	if log[0].Action != "project.delete" || log[0].Target != "hemligt" {
		t.Fatalf("loggen: %+v", log)
	}
}

func TestProjectMembersAndRoles(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	bo, _ := f.member("Bo")
	cia, _ := f.member("Cia")
	dan, _ := f.member("Dan")
	p := f.project(åsa, "kod")

	if err := f.AddProjectMember(åsa.ID, p.ID, "bo", ProjectRead); err != nil {
		t.Fatal(err)
	}
	expectErr(t, "samma igen", f.AddProjectMember(åsa.ID, p.ID, "Bo", ProjectWrite), ErrAlreadyMember)
	expectErr(t, "okänt konto", f.AddProjectMember(åsa.ID, p.ID, "Ingen", ProjectRead), ErrNotFound)
	expectErr(t, "ägare som roll", f.AddProjectMember(åsa.ID, p.ID, "Cia", ProjectOwner), ErrNotFound)

	// Bo har läsrätt: ser projektet och kanalen, men får inte skicka
	// kod eller ändra medlemmar.
	got, err := f.Project(bo.ID, p.ID)
	if err != nil || got.Role != ProjectRead {
		t.Fatalf("Bo ser: %+v, %v", got, err)
	}
	if _, err := f.Post(bo.ID, p.ChannelID, "hej"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.GitAccess(bo.ID, "kod", false); err != nil {
		t.Fatal(err)
	}
	_, err = f.GitAccess(bo.ID, "kod", true)
	expectErr(t, "skicka kod med läsrätt", err, ErrReadOnly)
	_, err = f.RecordPush(bo.ID, p.ID, "main", 1, "x")
	expectErr(t, "RecordPush med läsrätt", err, ErrReadOnly)
	expectErr(t, "medlem lägger till", f.AddProjectMember(bo.ID, p.ID, "Cia", ProjectRead), ErrNotOwner)
	expectErr(t, "medlem byter roll", f.SetProjectRole(bo.ID, p.ID, bo.ID, ProjectWrite), ErrNotOwner)
	expectErr(t, "medlem tar bort projektet", f.DeleteProject(bo.ID, p.ID), ErrNotOwner)
	if f.CanModerate(bo.ID, p.ChannelID) || !f.CanModerate(åsa.ID, p.ChannelID) {
		t.Fatal("bara ägaren ska få ta bort rader i projektets kanal")
	}

	if err := f.SetProjectRole(åsa.ID, p.ID, bo.ID, ProjectWrite); err != nil {
		t.Fatal(err)
	}
	if _, err := f.GitAccess(bo.ID, "kod", true); err != nil {
		t.Fatal(err)
	}
	expectErr(t, "ägaren byter sin egen roll", f.SetProjectRole(åsa.ID, p.ID, åsa.ID, ProjectRead), ErrOwnerMustRemain)
	expectErr(t, "ägaren lämnar", f.RemoveProjectMember(åsa.ID, p.ID, åsa.ID), ErrOwnerMustRemain)

	// Den som har projekt avstängt går inte att lägga till, och den som
	// får det avstängt i efterhand kommer inte åt något.
	if err := f.SetFeature(f.sysop.ID, cia.ID, FeatureProjects, false); err != nil {
		t.Fatal(err)
	}
	expectErr(t, "lägga till konto utan funktionen", f.AddProjectMember(åsa.ID, p.ID, "Cia", ProjectRead), ErrNotFound)
	if err := f.SetFeature(f.sysop.ID, bo.ID, FeatureProjects, false); err != nil {
		t.Fatal(err)
	}
	_, err = f.GitAccess(bo.ID, "kod", false)
	expectErr(t, "GitAccess utan funktionen", err, ErrFeatureOff)
	_, err = f.History(bo.ID, p.ChannelID, 0, 10)
	expectErr(t, "kanalen utan funktionen", err, ErrNotFound)
	f.SetFeature(f.sysop.ID, bo.ID, FeatureProjects, true)
	f.SetFeature(f.sysop.ID, cia.ID, FeatureProjects, true)

	// Gränsen är 3 medlemmar i testerna.
	if err := f.AddProjectMember(åsa.ID, p.ID, "Cia", ProjectRead); err != nil {
		t.Fatal(err)
	}
	expectErr(t, "för många medlemmar", f.AddProjectMember(åsa.ID, p.ID, "Dan", ProjectRead), ErrMemberLimit)

	members, err := f.ProjectMembers(cia.ID, p.ID)
	if err != nil || len(members) != 3 || members[0].Name != "Åsa" || members[1].Name != "Bo" || members[2].Role != ProjectRead {
		t.Fatalf("medlemmar: %+v, %v", members, err)
	}

	// Cia lämnar själv, och är sedan utanför.
	if err := f.RemoveProjectMember(cia.ID, p.ID, cia.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.Project(cia.ID, p.ID)
	expectErr(t, "efter att ha lämnat", err, ErrNotFound)
	expectErr(t, "medlem tar bort annan", f.RemoveProjectMember(bo.ID, p.ID, åsa.ID), ErrNotOwner)
	if err := f.RemoveProjectMember(åsa.ID, p.ID, bo.ID); err != nil {
		t.Fatal(err)
	}
	_ = dan
}

func TestProjectsSinceLast(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	bo, _ := f.member("Bo")
	p := f.project(åsa, "kod")
	if err := f.AddProjectMember(åsa.ID, p.ID, "Bo", ProjectWrite); err != nil {
		t.Fatal(err)
	}

	first, err := f.RecordPush(bo.ID, p.ID, "main", 3, "Första\x07 versionen")
	if err != nil {
		t.Fatal(err)
	}
	if first.Summary != "Första versionen" || first.Author != "Bo" || first.Project != "kod" {
		t.Fatalf("händelsen: %+v", first)
	}
	if to := f.rec.eventAudiences[0]; len(to) != 2 || !slices.Contains(to, åsa.ID) || !slices.Contains(to, bo.ID) {
		t.Fatalf("händelsen gick ut till %v", to)
	}
	second, _ := f.RecordPush(bo.ID, p.ID, "main", 1, "Rättar ett fel")
	f.RecordPush(åsa.ID, p.ID, "main", 1, "Min egen")

	// Åsa ser Bos två, inte sin egen.
	news, err := f.ProjectsSinceLast(åsa.ID, 5)
	if err != nil || len(news) != 1 || news[0].Unseen != 2 || len(news[0].Latest) != 2 || news[0].Latest[1].ID != second.ID {
		t.Fatalf("Sedan sist: %+v, %v", news, err)
	}
	if err := f.MarkProjectSeen(åsa.ID, p.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	if news, _ := f.ProjectsSinceLast(åsa.ID, 5); len(news) != 1 || news[0].Unseen != 1 {
		t.Fatalf("efter första märket: %+v", news)
	}
	f.MarkProjectSeen(åsa.ID, p.ID, second.ID)
	f.MarkProjectSeen(åsa.ID, p.ID, first.ID) // märket flyttas aldrig bakåt
	if news, _ := f.ProjectsSinceLast(åsa.ID, 5); len(news) != 0 {
		t.Fatalf("allt ska vara sett: %+v", news)
	}

	// Utan funktionen är svaret tomt, inte ett fel.
	f.SetFeature(f.sysop.ID, bo.ID, FeatureProjects, false)
	if news, err := f.ProjectsSinceLast(bo.ID, 5); err != nil || news != nil {
		t.Fatalf("utan funktionen: %+v, %v", news, err)
	}
}
