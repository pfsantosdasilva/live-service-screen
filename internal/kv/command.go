package kv

import (
	"strconv"
	"strings"

	"github.com/pfsantosdasilva/live-service-screen/internal/resp"
)

// reply writes the answer of a command. Commands return it instead of writing,
// so that the connection's write lock is not held while a command runs.
type reply func(*resp.Writer)

type command struct {
	minArgs, maxArgs int // arguments after the name; maxArgs < 0 means any number
	run              func(c *conn, args [][]byte) reply
}

var commands = map[string]command{
	"PING":   {0, 1, ping},
	"GET":    {1, 1, get},
	"SET":    {2, 2, set},
	"DEL":    {1, -1, del},
	"EXPIRE": {2, 2, expire},

	"PUBLISH": {2, 2, publish},
	// These two queue their own replies and may return nil.
	"SUBSCRIBE":   {1, -1, subscribe},
	"UNSUBSCRIBE": {0, -1, unsubscribe},
}

var allowedSubscribed = map[string]bool{"PING": true, "SUBSCRIBE": true, "UNSUBSCRIBE": true}

// dispatch runs one command. args has at least the name. Error replies are
// built only from our own text, never from what the peer sent.
func dispatch(c *conn, args [][]byte) reply {
	name := strings.ToUpper(string(args[0]))
	cmd, ok := commands[name]
	if !ok {
		return errorReply("ERR unknown command")
	}
	if c.sub != nil && !allowedSubscribed[name] {
		return errorReply("ERR only SUBSCRIBE, UNSUBSCRIBE and PING are allowed while subscribed")
	}
	args = args[1:]
	if len(args) < cmd.minArgs || (cmd.maxArgs >= 0 && len(args) > cmd.maxArgs) {
		return errorReply("ERR wrong number of arguments for '" + strings.ToLower(name) + "' command")
	}
	return cmd.run(c, args)
}

func errorReply(msg string) reply { return func(w *resp.Writer) { w.WriteError(msg) } }

func simpleReply(s string) reply { return func(w *resp.Writer) { w.WriteSimpleString(s) } }

func integerReply(n int64) reply { return func(w *resp.Writer) { w.WriteInteger(n) } }

func bulkReply(b []byte) reply { return func(w *resp.Writer) { w.WriteBulk(b) } }

func ping(c *conn, args [][]byte) reply {
	// A subscriber gets an array, so that it cannot be taken for a message.
	if c.sub != nil {
		var msg []byte
		if len(args) == 1 {
			msg = args[0]
		}
		return func(w *resp.Writer) {
			w.WriteArrayHeader(2)
			w.WriteBulk([]byte("pong"))
			w.WriteBulk(msg)
		}
	}
	if len(args) == 1 {
		return bulkReply(args[0])
	}
	return simpleReply("PONG")
}

func get(c *conn, args [][]byte) reply {
	v, ok := c.store.Get(string(args[0]))
	if !ok {
		return (*resp.Writer).WriteNull
	}
	return bulkReply(v)
}

func set(c *conn, args [][]byte) reply {
	if err := c.store.Set(string(args[0]), args[1]); err != nil {
		return errorReply("OOM store limit reached")
	}
	return simpleReply("OK")
}

func del(c *conn, args [][]byte) reply {
	keys := make([]string, len(args))
	for i, a := range args {
		keys[i] = string(a)
	}
	return integerReply(int64(c.store.Del(keys...)))
}

func expire(c *conn, args [][]byte) reply {
	seconds, err := strconv.ParseInt(string(args[1]), 10, 64)
	if err != nil {
		return errorReply("ERR value is not an integer or out of range")
	}
	if c.store.Expire(string(args[0]), seconds) {
		return integerReply(1)
	}
	return integerReply(0)
}

func publish(c *conn, args [][]byte) reply {
	// The arguments are fresh copies from the reader that nothing changes, so
	// they can be shared with the subscribers.
	return integerReply(int64(c.hub.publish(args[0], args[1])))
}

func subscribe(c *conn, args [][]byte) reply {
	names := make([]string, len(args))
	for i, a := range args {
		if len(a) > MaxChannelNameLen {
			return errorReply("ERR channel name too long")
		}
		names[i] = string(a)
	}
	entering := c.sub == nil
	if entering {
		c.enterSubscribed()
	}
	if !c.hub.subscribe(c.sub, names) {
		if entering {
			c.leaveSubscribed()
		}
		return errorReply("ERR too many channels")
	}
	return nil
}

func unsubscribe(c *conn, args [][]byte) reply {
	names := make([]string, len(args))
	for i, a := range args {
		names[i] = string(a)
	}
	if c.sub == nil {
		if len(names) == 0 {
			return confirmation("unsubscribe", nil, 0)
		}
		return func(w *resp.Writer) {
			for _, name := range names {
				confirmation("unsubscribe", &name, 0)(w)
			}
		}
	}
	if c.hub.unsubscribe(c.sub, names) == 0 {
		c.leaveSubscribed()
	}
	return nil
}
