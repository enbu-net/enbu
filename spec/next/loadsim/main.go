package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// The "home" link of test/perf/network.go: 120 ms, 50 Mbit/s down, 10 up.
const (
	homeRTT  = 120 * time.Millisecond
	homeDown = 50e6 / 8
	homeUp   = 10e6 / 8
	ghcrPage = 100
)

func kb(b int) string { return fmt.Sprintf("%.1f KB", float64(b)/1000) }

func ms(m *Meter) string {
	return fmt.Sprintf("%d req, %d RTT, %s, %.2f s", m.Total(), m.Rounds, kb(m.Down+m.Up),
		m.Time(homeRTT, homeDown, homeUp).Seconds())
}

func breakdown(c *Change) string {
	var parts []string
	for _, k := range sortedKeys(c.Objects) {
		parts = append(parts, fmt.Sprintf("%s %s", k, kb(c.Objects[k])))
	}
	return strings.Join(parts, ", ")
}

func report(w io.Writer, people []int) {
	fmt.Fprintln(w, "## Membership change (one scope, 3 devices per person, 1 Recovery Code)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| People | Depth | Authority writes (add) | of which | Authority writes (remove) | Member download, add (avg / max) | Member download, remove (avg / max) | Member RTT |")
	fmt.Fprintln(w, "| ---: | ---: | --- | --- | --- | --- | --- | ---: |")
	for _, n := range people {
		r := Membership(n)
		fmt.Fprintf(w, "| %d | %d | %s | %s | %s | %s / %s | %s / %s | %d |\n", n, r.Depth,
			kb(r.Add.Meter.Up), breakdown(r.Add), kb(r.Remove.Meter.Up),
			kb(r.MemberAdd.Bytes), kb(r.MemberAdd.MaxBytes), kb(r.MemberRemove.Bytes), kb(r.MemberRemove.MaxBytes),
			r.MemberRemove.Rounds)
	}
	fmt.Fprintf(w, "\nAnchor record: %s at seq 1, %s at seq 1,000 (with one recovery seal).\n\n",
		kb(anchorSize(skipCount(1), 1)), kb(anchorSize(skipCount(1000), 1)))

	for _, n := range []int{1000, 10000} {
		fmt.Fprintf(w, "## Device back after k changes (%d people)\n\n", n)
		fmt.Fprintln(w, "| k | Anchors walked | As specified | Batched by name |")
		fmt.Fprintln(w, "| ---: | ---: | --- | --- |")
		for _, b := range Back(n, []int{1, 10, 100, 1000}) {
			fmt.Fprintf(w, "| %d | %d | %s | %s |\n", b.K, b.Walked, ms(b.Spec), ms(b.Batch))
		}
		fmt.Fprintln(w)
	}

	fmt.Fprintln(w, "## New device opening one scope (after approval, Root chain not counted)")
	fmt.Fprintln(w)
	for _, n := range people {
		fmt.Fprintf(w, "- %d people: %s\n", n, ms(Join(n)))
	}

	fmt.Fprintln(w, "\n## Sync with nothing new, and the registry load of a whole workspace")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Every device syncs every 5 minutes for 8 hours a day (96 syncs).")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| Scopes | Inbox tags | One sync | Requests per day, 3,000 devices | Average over the 8 hours |")
	fmt.Fprintln(w, "| ---: | ---: | --- | ---: | ---: |")
	for _, s := range []int{1, 20, 100, 500} {
		inbox := 55 + 2*s
		m := SyncIdle(s, inbox, ghcrPage)
		day := 3000 * 96 * m.Total()
		fmt.Fprintf(w, "| %d | %d | %s | %d | %.0f req/s |\n", s, inbox, ms(m), day, float64(day)/(8*3600))
	}

	fmt.Fprintln(w, "\n## Inbox after a year, 20 scopes cutting daily")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Deletes are package-version deletes (GitHub REST API). 86,400 a day is one a second (performance.md); 12,000 a day is GitHub's 500 content-generating requests an hour, if deletes count as such.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| Commits a day | Deletes needed a day | Delete limit a day | Backlog after a year | Inbox tags | Listing pages per sync |")
	fmt.Fprintln(w, "| ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, c := range []int{55, 1000, 10000, 50000} {
		for _, limit := range []int{86400, 12000} {
			r := Inbox(c, 20, limit, ghcrPage)
			fmt.Fprintf(w, "| %d | %d | %d | %d | %d | %d |\n", c, r.DeletesNeeded, limit, r.Backlog, r.Inbox, r.Pages)
		}
	}
}

func main() {
	big := flag.Bool("big", true, "include 10,000 people")
	flag.IntVar(&seatsPerPage, "seats", seatsPerPage, "seats per seat page")
	flag.IntVar(&probeConcurrency, "probes", probeConcurrency, "name probes a device has outstanding at once (0: unbounded)")
	flag.IntVar(&fetchConcurrency, "fetches", fetchConcurrency, "object transfers a device has outstanding at once (0: unbounded)")
	flag.Parse()
	people := []int{10, 100, 1000}
	if *big {
		people = append(people, 10000)
	}
	report(os.Stdout, people)
}
