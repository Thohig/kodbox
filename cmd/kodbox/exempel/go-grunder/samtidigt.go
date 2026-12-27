package main

import (
	"fmt"
	"sync"
	"time"
)

// Räknare får användas av flera goroutiner samtidigt, tack vare låset.
type Räknare struct {
	lås   sync.Mutex
	antal int
}

func (r *Räknare) Öka() {
	r.lås.Lock()
	defer r.lås.Unlock()
	r.antal++
}

func visaSamtidigt() {
	// go startar en funktion som körs vid sidan av. En kanal skickar
	// värden mellan dem.
	svar := make(chan int)
	go func() {
		for i := 1; i <= 3; i++ {
			svar <- i * i // väntar tills någon tar emot
		}
		close(svar) // säger att det inte kommer mer
	}()
	for v := range svar { // slutar när kanalen stängs
		fmt.Println("fick", v)
	}

	// En WaitGroup väntar tills alla är klara.
	var r Räknare
	var alla sync.WaitGroup
	for i := 0; i < 100; i++ {
		alla.Add(1)
		go func() {
			defer alla.Done()
			r.Öka()
		}()
	}
	alla.Wait()
	fmt.Println("räknat till", r.antal)

	// select väntar på det som händer först.
	långsam := make(chan string)
	go func() {
		time.Sleep(200 * time.Millisecond)
		långsam <- "klar"
	}()
	select {
	case v := <-långsam:
		fmt.Println(v)
	case <-time.After(20 * time.Millisecond):
		fmt.Println("orkade inte vänta")
	}

	// Prova: ta bort låset i Öka och kör flera gånger. Blir det alltid
	// 100?
}
