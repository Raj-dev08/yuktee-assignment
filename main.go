package main

import (
	"fmt"
	"net/http"
)

func main() {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /leads/{id}/claim", claimLead)
	mux.HandleFunc("POST /leads/{id}/release", releaseLead)

	fmt.Println("Server running on :8080")

	if err := http.ListenAndServe(":8080", mux); err != nil {
		panic(err)
	}
}

func claimLead(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	fmt.Fprintf(w, "claim lead %s", id)
}

func releaseLead(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	fmt.Fprintf(w, "release lead %s", id)
}
