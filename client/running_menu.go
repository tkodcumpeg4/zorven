package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/tkodcumpeg4/zorven/client/i18n"
)

// Bu cihazda zaten bir istemci calisirken `zorven` (ya da `zorven 8080`) yazildiginda ikinci bir ajan
// baslatmak yerine kullaniciya ne yapmak istedigi sorulur. Etkilesimli olmayan kullanimda (betik, boru)
// soru sorulmaz; cagiran eski aciklayici hatayi dondurur.
type runningChoice int

const (
	choiceSettings runningChoice = iota + 1
	choiceStatus
	choiceNew
	choiceCancel
)

// askRunningClient menuyu yazar ve secimi okur. Bos girdi (yalniz Enter) varsayilan olarak ayarlardir;
// gecersiz girdide en cok uc kez yeniden sorulur, sonra vazgecilir. Girdi biterse (EOF) vazgecilir.
func askRunningClient(in io.Reader, out io.Writer, kind string, reachable bool, target string) runningChoice {
	fmt.Fprintln(out, i18n.T("run.menu.title", kind))
	if !reachable {
		fmt.Fprintln(out, i18n.T("run.menu.denied"))
	}
	if target != "" {
		fmt.Fprintln(out, i18n.T("run.menu.target", target))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "  1) "+i18n.T("run.menu.settings"))
	fmt.Fprintln(out, "  2) "+i18n.T("run.menu.status"))
	fmt.Fprintln(out, "  3) "+i18n.T("run.menu.new"))
	fmt.Fprintln(out, "  4) "+i18n.T("run.menu.cancel"))
	r := bufio.NewReader(in)
	for try := 0; try < 3; try++ {
		fmt.Fprint(out, i18n.T("run.menu.prompt"))
		line, err := r.ReadString('\n')
		s := strings.TrimSpace(line)
		switch s {
		case "", "1":
			if err != nil && s == "" {
				return choiceCancel // girdi kapali: varsayilani kendiliginden secme
			}
			return choiceSettings
		case "2":
			return choiceStatus
		case "3":
			return choiceNew
		case "4", "q", "Q":
			return choiceCancel
		}
		if err != nil {
			return choiceCancel
		}
		fmt.Fprintln(out, i18n.T("run.menu.invalid"))
	}
	return choiceCancel
}

// allowSecondClient: ZORVEN_ALLOW_SECOND_CLIENT=1, menudeki "yine de yeni istemci"
// seceneginin etkilesimsiz karsiligidir (betikler, yerel uctan uca testler: bu makinede
// hep calisan bir sistem servisi varken ayri bir belirtecle ikinci istemci baslatmak).
// Varsayilan davranis degismez: degisken yoksa calisan istemci algilaninca yeni ajan baslamaz.
func allowSecondClient() bool {
	v := os.Getenv("ZORVEN_ALLOW_SECOND_CLIENT")
	return v != "" && v != "0"
}
