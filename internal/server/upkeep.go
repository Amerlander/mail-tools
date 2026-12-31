package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
)

// --- Second copy and file check (internal/backup/upkeep.go). They run in the background after every backup and
// re-sorting, whoever started it, and make way for the next one: sperreVorIndex pauses them, indexNachholen lets them go
// on. A restart does not wait for them, they go on after it.

var (
	upkeepStart = time.Minute      // after the start of the program
	upkeepEvery = 10 * time.Minute // is anything due, is the copy within reach again?
)

// RunUpkeep looks regularly whether something is due, until ctx ends. So it does for the old senders (search.CheckOld), and for moves on the
// server the backup has not followed (aufholen).
func (S *Server) RunUpkeep(ctx context.Context) {
	u := S.s.Upkeep
	if u == nil {
		return
	}
	t := time.NewTimer(upkeepStart)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			u.Pause()
			return
		case <-t.C:
			S.s.aufholen()
			u.Kick(false)
			S.s.checkOld()
			S.s.regelHinweisJetzt() // so that the number is there when the owner looks
			t.Reset(upkeepEvery)
		}
	}
}

// upkeepResume lets copy and check go on once nothing changes the backup any more. Call under s.mu.
func (s *server) upkeepResume() {
	if s.Upkeep != nil && s.sucheGrund() == "" {
		s.Upkeep.Resume()
	}
}

func (s *server) uebersichtDateien(u *uebersicht, add func(area, format string, args ...any)) error {
	if s.Upkeep == nil {
		return nil
	}
	st, err := s.Upkeep.Status()
	if err != nil {
		return err
	}
	u.Expiry = &st.Expiry
	if n := len(st.Check.Findings) + st.Check.More; n > 0 {
		add(bereichBackup, "%s", befundText(st.Check))
	}
	for _, text := range copyFindingTexts(st.Copy.Check) {
		add(bereichBackup, "%s", text)
	}
	if c := st.Copy; c.Behind() {
		text := lang.T("Die zweite Kopie ist im Rückstand")
		if c.Stopped {
			text = lang.T("Die zweite Kopie ist angehalten")
		}
		if c.Pending > 0 {
			if c.Pending == 1 {
				text += lang.T(", 1 Mail fehlt dort")
			} else {
				text += lang.T(", %d Mails fehlen dort", c.Pending)
			}
		}
		if c.Error != "" && !c.Stopped {
			text += ": " + satz(c.Error)
		}
		add(bereichBackup, "%s", satz(text))
	} else if c.Dir != "" && c.CompleteAt != "" && c.Pending == 0 && len(c.Check.Findings) == 0 {
		u.Backup.Copy = true
	}
	return nil
}

// befundText: „3 gesicherte Mails sind nicht mehr in Ordnung: 1 fehlt, 2 beschädigt.“
func befundText(c backup.CheckStatus) string {
	n := map[string]int{}
	for _, f := range c.Findings {
		n[f.Kind]++
	}
	var teile []string
	if k := n[backup.KindMissing]; k > 0 {
		teile = append(teile, lang.T("%d unvollständig oder weg", k))
	}
	if k := n[backup.KindDamaged]; k > 0 {
		teile = append(teile, lang.T("%d beschädigt", k))
	}
	if k := n[backup.KindChanged]; k > 0 {
		teile = append(teile, lang.T("%d verändert", k))
	}
	if c.More > 0 {
		teile = append(teile, lang.T("%d weitere", c.More))
	}
	if len(c.Findings)+c.More == 1 {
		return map[string]string{
			backup.KindMissing: lang.T("Eine gesicherte Mail fehlt ganz oder teilweise."),
			backup.KindDamaged: lang.T("Eine gesicherte Mail ist beschädigt."),
			backup.KindChanged: lang.T("Eine gesicherte Mail wurde nach dem Sichern verändert."),
		}[c.Findings[0].Kind]
	}
	return lang.T("%d gesicherte Mails sind nicht mehr wie gesichert: %s.", len(c.Findings)+c.More, strings.Join(teile, ", "))
}

// copyFindingTexts: what the check of the second copy found and could not put right, for the overview. First the mails
// that are nowhere else.
func copyFindingTexts(c backup.CopyCheckStatus) (out []string) {
	only, server, failed := c.More, 0, 0
	for _, f := range c.Findings {
		switch {
		case !f.Only:
			failed++
		case f.Server:
			server++
			only++
		default:
			only++
		}
	}
	if only > 0 {
		text := lang.T("Eine Mail, die nur in der zweiten Kopie liegt, ist dort beschädigt oder fehlt. Eine unversehrte Fassung zum Holen gibt es nicht.")
		if only > 1 {
			text = lang.T("%d Mails, die nur in der zweiten Kopie liegen, sind dort beschädigt oder fehlen. Unversehrte Fassungen zum Holen gibt es nicht.", only)
		}
		switch {
		case server > 0 && only == 1:
			text += lang.T(" Sie kann noch auf dem Mailserver liegen.")
		case server > 0 && server == only:
			text += lang.T(" Sie können noch auf dem Mailserver liegen.")
		case server == 1:
			text += lang.T(" Eine davon kann noch auf dem Mailserver liegen.")
		case server > 1:
			text += lang.T(" %d davon können noch auf dem Mailserver liegen.", server)
		}
		out = append(out, text)
	}
	if failed == 1 {
		out = append(out, lang.T("Eine Mail ist in der zweiten Kopie beschädigt oder fehlt dort und ließ sich nicht aus dem Backup ersetzen."))
	} else if failed > 1 {
		out = append(out, lang.T("%d Mails sind in der zweiten Kopie beschädigt oder fehlen dort und ließen sich nicht aus dem Backup ersetzen.", failed))
	}
	return out
}

// --- API

func (s *server) upkeepGet(w http.ResponseWriter, r *http.Request) {
	st, err := s.Upkeep.Status()
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, st)
}

func (s *server) upkeepCheck(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	grund := s.sucheGrund()
	s.mu.Unlock()
	if grund != "" {
		sendJSON(w, 409, apiError{Error: lang.T("Gerade ändert sich das Backup. Bitte warten, bis das fertig ist, dann prüfen.")})
		return
	}
	s.Upkeep.Kick(true)
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// upkeepAccept: the owner confirmed that a mail on the list is right as it is now.
func (s *server) upkeepAccept(w http.ResponseWriter, r *http.Request) {
	var b struct{ Account, Path string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.mu.Lock() // no backup may start in between; it takes a moment at most
	defer s.mu.Unlock()
	if s.sucheGrund() != "" {
		sendJSON(w, 409, apiError{Error: lang.T("Gerade ändert sich das Backup. Bitte warten, bis das fertig ist.")})
		return
	}
	if err := s.Upkeep.Accept(b.Account, b.Path); err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// upkeepRepair: the owner confirmed that a mail on the list gets its intact version back from the second copy.
func (s *server) upkeepRepair(w http.ResponseWriter, r *http.Request) {
	var b struct{ Account, Path string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	rep, err := s.Upkeep.PrepareRepair(b.Account, b.Path) // not under s.mu: the drive of the copy may be slow
	if err != nil {
		statusFehler(w, err)
		return
	}
	s.sperreVorIndex()
	defer s.mu.Unlock() // no backup or re-sorting may start in between; it takes a moment at most
	if grund := s.belegtOderIndex(); grund != "" {
		s.indexNachholen(false)
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	err = rep.Apply()
	s.indexNachholen(err == nil) // the search finds a mail that was missing again
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// copyPut: {dir} chooses the folder of the second copy, {keepMonths} how long the backup folder keeps mails (0: all),
// {checkEvery} how often the files of the copy are checked (week, month, quarter), {lastMonths} how long mails stay at the last place, the copy or without one
// the backup folder (0: for good). The last one deletes nothing, it only makes the overview ask (expiry.go). {stopped} stops everything that is done with the
// copy, or lets it go on.
func (s *server) copyPut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Dir        *string
		KeepMonths *int
		CheckEvery *string
		LastMonths *int
		Stopped    *bool
	}
	if err := body(r, &b); err != nil || b.Dir == nil && b.KeepMonths == nil && b.CheckEvery == nil && b.LastMonths == nil && b.Stopped == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Bitte einen Ordner angeben."), Field: "dir"})
		return
	}
	var err error
	if b.Dir != nil {
		err = s.Upkeep.SetCopyDir(*b.Dir)
	}
	if err == nil && b.KeepMonths != nil {
		err = s.Upkeep.SetKeep(*b.KeepMonths)
	}
	if err == nil && b.CheckEvery != nil {
		err = s.Upkeep.SetCheckEvery(*b.CheckEvery)
	}
	if err == nil && b.LastMonths != nil {
		err = s.Upkeep.SetLast(*b.LastMonths)
	}
	if err == nil && b.Stopped != nil {
		err = s.Upkeep.StopCopy(*b.Stopped)
	}
	if err != nil {
		statusFehler(w, err)
		return
	}
	s.upkeepGet(w, r)
}

// backupAges: how old the mails of the backup are and what space they take.
func (s *server) backupAges(w http.ResponseWriter, r *http.Request) {
	a, err := s.Upkeep.Ages()
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, a)
}

// copyKeepPlan: what the period ?months= would mean. Changes nothing.
func (s *server) copyKeepPlan(w http.ResponseWriter, r *http.Request) {
	months, err := strconv.Atoi(r.URL.Query().Get("months"))
	if err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Bitte einen Zeitraum angeben.")})
		return
	}
	p, err := s.Upkeep.PlanKeep(months)
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, p)
}

func (s *server) copyRun(w http.ResponseWriter, r *http.Request) {
	s.Upkeep.Kick(false)
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// copyCheck: the owner wants the files of the second copy checked now.
func (s *server) copyCheck(w http.ResponseWriter, r *http.Request) {
	if err := s.Upkeep.CheckCopy(); err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// copyAccept: the owner confirmed that what is lost of a mail that is only in the second copy is lost.
func (s *server) copyAccept(w http.ResponseWriter, r *http.Request) {
	var b struct{ Account, Path string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	a, err := s.Upkeep.PrepareCopyAccept(b.Account, b.Path) // not under s.mu: the drive of the copy may be slow
	if err != nil {
		statusFehler(w, err)
		return
	}
	s.sperreVorIndex()
	defer s.mu.Unlock()
	if grund := s.belegtOderIndex(); grund != "" {
		s.indexNachholen(false)
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	err = a.Apply()
	s.indexNachholen(err == nil) // the search forgets a mail that is gone
	if err != nil {
		statusFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}
