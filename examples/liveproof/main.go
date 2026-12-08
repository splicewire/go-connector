// Command liveproof signs in, writes, reads, cleans up and is refused, against a server you name.
//
// The tests of this module never use a network. This program does: it is the proof that the
// generated methods and the runtime work against a real server. Run it against a fresh install or
// a worktree host, never a site that holds real data, because it signs in, it creates and deletes
// one thread, and it creates one composition that stays: the client has no method that deletes a
// composition.
//
//	SPLICEWIRE_BASE_URL=http://acme.example.localhost:8000 \
//	SPLICEWIRE_EMAIL=someone@example.test \
//	SPLICEWIRE_PASSWORD=... \
//	go run ./examples/liveproof
//
// SPLICEWIRE_BASE_URL is the host of the tenant the account belongs to. The account has to be an
// admin of that tenant, and the tenant must have no Arranger bound, which is how a fresh install
// starts: the last step reads an augmentation run and expects the refusal the API declares for a
// tenant without one.
//
// The program prints one line for each step. It exits with 1 at the first step that does not hold
// and with 2 when a variable is missing. The token it is given stays in memory: it is never
// printed, and neither is a response body.
//
// go run prints the program's exit status on a line and exits with 1 itself, whatever the status
// was. To read the status, build the program and run what was built:
//
//	go build -o /somewhere/liveproof ./examples/liveproof
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	splicewire "github.com/splicewire/go-connector"
	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/runtime"
)

// unknownID is a well-formed id that no thread has.
const unknownID = "00000000-0000-4000-8000-000000000000"

// unknownDigest is a well-formed brief digest that no augmentation run has.
const unknownDigest = "0000000000000000000000000000000000000000000000000000000000000000"

func main() {
	// The three values stay in variables of their own. A struct would print its fields, the
	// password among them, under any fmt verb.
	baseURL, email, password, err := settings()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	if err := run(context.Background(), baseURL, email, password); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED    "+err.Error())
		os.Exit(1)
	}

	fmt.Println("ok        every step held")
}

// settings reads where to call and who to sign in as.
func settings() (baseURL, email, password string, err error) {
	if baseURL, err = required("SPLICEWIRE_BASE_URL"); err != nil {
		return "", "", "", err
	}
	if email, err = required("SPLICEWIRE_EMAIL"); err != nil {
		return "", "", "", err
	}
	if password, err = required("SPLICEWIRE_PASSWORD"); err != nil {
		return "", "", "", err
	}
	return baseURL, email, password, nil
}

func required(name string) (string, error) {
	value := os.Getenv(name)
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("set %s: the top of examples/liveproof/main.go says what it holds", name)
	}
	return value, nil
}

func run(ctx context.Context, baseURL, email, password string) error {
	// The client with no token is built from the two halves, so the base URL is printed as the
	// runtime reads it. The client with the token, below, is built the way a caller builds one.
	base, err := runtime.New(baseURL)
	if err != nil {
		return failed("build a client", err)
	}
	anonymous := api.NewClient(base)

	fmt.Printf("server    %s\n", base.BaseURL())

	// A call without a token is refused, and the refusal arrives as an error that holds the
	// response.
	_, err = anonymous.Thread.ListThread(ctx, api.ThreadListThreadInput{})
	failure, err := refused("list threads without a token", err, 401)
	if err != nil {
		return err
	}
	fmt.Printf("refused   GET    /splice/tower/threads, no token -> %s error, status %d\n",
		failure.Kind, failure.Status())

	// Sign in through the generated method. The token is read out of the response and kept in
	// memory.
	response, err := anonymous.Auth.Login(ctx, api.AuthCreateLoginInput{
		Credentials: map[string]string{"email": email, "password": password},
	})
	if err != nil {
		return failed("sign in", err)
	}
	token, err := textAt(response, "data.accessToken")
	if err != nil {
		return failed("read the token", err)
	}
	fmt.Printf("sign-in   POST   /api/v1/login -> status %d, a token came back (not printed)\n", response.Status)

	client, err := splicewire.New(baseURL, splicewire.WithToken(token))
	if err != nil {
		return failed("build a client with the token", err)
	}

	// Write: create a thread, and read the typed record the server returns.
	title := fmt.Sprintf("live proof %d", time.Now().Unix())
	created, err := client.Thread.CreateThread(ctx, api.ThreadCreateThreadInput{Title: runtime.Ptr(title)})
	if err != nil {
		return failed("create a thread", err)
	}
	if created.Title == nil || *created.Title != title {
		return fmt.Errorf("create a thread: sent the title %q, got back %s", title, shown(created.Title))
	}
	id := created.ID
	fmt.Printf("write     POST   /splice/tower/threads -> thread %s, titled as sent\n", id)

	// Read: a typed list, filtered by a query argument, with the new thread in it.
	listed, err := client.Thread.ListThread(ctx, filteredBy(id))
	if err != nil {
		return failed("list threads", err)
	}
	found := false
	for _, thread := range listed {
		found = found || thread.ID == id
	}
	if !found {
		return fmt.Errorf("list threads: thread %s is not among the %d returned", id, len(listed))
	}
	fmt.Printf("read      GET    /splice/tower/threads?filter[id]=<the new id> -> "+
		"%d thread(s), the new one among them\n", len(listed))

	// The same list for an id no thread has is empty, so the query argument reached the server.
	listed, err = client.Thread.ListThread(ctx, filteredBy(unknownID))
	if err != nil {
		return failed("list threads for an unknown id", err)
	}
	if len(listed) != 0 {
		return fmt.Errorf("list threads for an unknown id: expected none, got %d", len(listed))
	}
	fmt.Println("read      GET    /splice/tower/threads?filter[id]=<an unknown id> -> 0 threads")

	// Read: one record, through a method that returns the response as it arrived.
	response, err = client.Thread.GetThread(ctx, id)
	if err != nil {
		return failed("get the thread", err)
	}
	read, err := textAt(response, "data.id")
	if err != nil {
		return failed("read the thread", err)
	}
	if read != id {
		return fmt.Errorf("get the thread: the record is not thread %s", id)
	}
	fmt.Printf("read      GET    /splice/tower/threads/%s -> status %d, the same id\n", id, response.Status)

	// Write: delete it, so a run leaves no thread behind. The token it signed in for stays until it
	// expires.
	deleted, err := client.Thread.DeleteThread(ctx, id)
	if err != nil {
		return failed("delete the thread", err)
	}
	if deleted.ID != id {
		return fmt.Errorf("delete the thread: the server named thread %s, not %s", deleted.ID, id)
	}
	fmt.Printf("write     DELETE /splice/tower/threads/%s -> the deleted thread came back\n", id)

	// The deleted thread is refused, with the code the API gives for a record that is not there.
	_, err = client.Thread.GetThread(ctx, id)
	failure, err = refused("get the deleted thread", err, 404)
	if err != nil {
		return err
	}
	code, _ := textAt(failure.Response, "meta.code")
	if code != "record_not_found" {
		return fmt.Errorf("get the deleted thread: expected the code record_not_found, got %q", code)
	}
	fmt.Printf("refused   GET    /splice/tower/threads/%s -> %s error, status %d, code %s\n",
		id, failure.Kind, failure.Status(), code)

	// Write: create a composition, the record the last step needs. No method deletes one, so it
	// stays.
	title = fmt.Sprintf("live proof %d", time.Now().Unix())
	composition, err := client.Compositions.Create(ctx, api.CompositionsCreateCompositionInput{
		Payload: map[string]string{"title": title},
	})
	if err != nil {
		return failed("create a composition", err)
	}
	if composition.Title == nil || *composition.Title != title {
		return fmt.Errorf("create a composition: sent the title %q, got back %s", title, shown(composition.Title))
	}
	id = composition.ID
	fmt.Printf("write     POST   /splice/tower/compositions -> composition %s, titled as sent\n", id)

	// The one refusal the API declares. A tenant with no Arranger bound cannot read an augmentation
	// run, and the 422 it gets arrives as the record the operation declares, not as an API error.
	_, err = client.Compositions.Augmentation(ctx, id, api.CompositionsAugmentationCompositionInput{
		BriefDigest: runtime.Ptr(unknownDigest),
	})
	if err == nil {
		return errors.New("read an augmentation run: the call succeeded, so this tenant has an " +
			"Arranger bound and this server cannot show the declared refusal")
	}
	var refusal *api.AugmentationErrorDataCfe0392f
	if !errors.As(err, &failure) || failure.Kind != runtime.KindRefusal || !errors.As(err, &refusal) {
		return failed("read an augmentation run", err)
	}
	if failure.Status() != 422 || refusal.Code != api.AugmentationErrorCode1dbbf543BindingAbsent {
		return fmt.Errorf("read an augmentation run: expected status 422 and the code %s, got %d and %q",
			api.AugmentationErrorCode1dbbf543BindingAbsent, failure.Status(), refusal.Code)
	}
	fmt.Printf("refused   GET    /splice/tower/compositions/%s/augmentation -> %s error as %T, status %d, code %s\n",
		id, failure.Kind, refusal, failure.Status(), refusal.Code)

	return nil
}

// filteredBy is the list arguments that keep the threads with this id.
func filteredBy(id string) api.ThreadListThreadInput {
	return api.ThreadListThreadInput{Filter: map[string]string{"id": id}}
}

// refused is the error of a call that had to be refused with an API error of one status. A call
// that succeeded, or failed another way, is a failed step.
func refused(step string, err error, status int) (*runtime.Error, error) {
	if err == nil {
		return nil, fmt.Errorf("%s: the call succeeded, and it had to be refused", step)
	}
	var failure *runtime.Error
	if !errors.As(err, &failure) || failure.Kind != runtime.KindAPI {
		return nil, failed(step, err)
	}
	if failure.Status() != status {
		return nil, fmt.Errorf("%s: expected status %d, got %d", step, status, failure.Status())
	}
	return failure, nil
}

// textAt is the non-empty string at a path of a response's body.
func textAt(response *runtime.Response, path string) (string, error) {
	found, err := response.FindAt(path)
	if err != nil {
		return "", err
	}
	return found.Text()
}

// failed says what went wrong in a step: the error, and the message and code the API gave when it
// answered with them, under message and meta.code, or under code for a declared refusal. The body
// itself is never printed, because a sign-in response holds a token.
func failed(step string, err error) error {
	message := step + ": " + strings.TrimPrefix(err.Error(), "splicewire: ")

	var failure *runtime.Error
	if errors.As(err, &failure) && failure.Response != nil {
		for _, path := range []string{"message", "meta.code", "code"} {
			if text, absent := textAt(failure.Response, path); absent == nil {
				message += " [" + text + "]"
			}
		}
	}

	return errors.New(message)
}

// shown is a title the server returned, for a message.
func shown(title *string) string {
	if title == nil {
		return "none"
	}
	return fmt.Sprintf("%q", *title)
}
