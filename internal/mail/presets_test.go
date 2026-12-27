package mail

import "testing"

func TestGuess(t *testing.T) {
	a, note, known, refuse := Guess(" Bo@Gmail.com ")
	if !known || refuse != "" || note == "" || a.IMAPHost != "imap.gmail.com" || a.SMTPPort != 465 || a.Username != "Bo@Gmail.com" {
		t.Fatalf("gmail: %+v %q %v %q", a, note, known, refuse)
	}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	if a, _, known, _ := Guess("bo@me.com"); !known || a.SMTPPort != 587 || a.Validate() != nil {
		t.Fatalf("icloud: %+v", a)
	}
	if _, _, known, refuse := Guess("bo@hotmail.com"); known || refuse == "" {
		t.Fatal("hotmail ska nekas")
	}
	if _, _, known, refuse := Guess("bo@example.com"); known || refuse != "" {
		t.Fatal("en okänd leverantör fylls i för hand")
	}
}
