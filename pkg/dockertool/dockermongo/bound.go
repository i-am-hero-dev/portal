package dockermongo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// errOther is the reason when the server at the address is not the one that was started, or
// none answers there. Nothing was done then.
var errOther = errors.New("not the server of the test")

// onceDialer connects until it is closed.
type onceDialer struct {
	net.Dialer
	closed atomic.Bool
}

func (d *onceDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if d.closed.Load() {
		return nil, errors.New("no second connection: another server may have the port")
	}
	return d.Dialer.DialContext(ctx, network, address)
}

// afterCheck is called between the check of a server and the work on it; tests replace it.
var afterCheck = func(*mongo.Client) {}

// onServer does the work on the server that was started under this host name, and on no
// other one. All that is dropped or emptied goes through it. A check alone would not do: the
// driver connects again by itself, and the port may belong to another MongoDB by then. So the
// client has one connection, which is checked after no other can be made. When it ends, the
// work ends with an error.
func onServer(uri, host string, limit time.Duration, do func(context.Context, *mongo.Client) error) (err error) {
	dialer := &onceDialer{}
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetServerSelectionTimeout(3 * time.Second).
		SetMaxPoolSize(1).SetDialer(dialer))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Disconnect(context.Background())) }()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if err := client.Ping(ctx, nil); err != nil {
		return fmt.Errorf("%w: %w", errOther, err)
	}
	dialer.closed.Store(true)
	if err := isServer(ctx, client, host); err != nil {
		return fmt.Errorf("%w: %w", errOther, err)
	}
	afterCheck(client)
	return do(ctx, client)
}

// isServer says whether the client is on the server that was started under this host name:
// the port may belong to another one by now.
func isServer(ctx context.Context, client *mongo.Client, host string) error {
	var info struct {
		System struct {
			Hostname string `bson:"hostname"`
		} `bson:"system"`
	}
	if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "hostInfo", Value: 1}}).Decode(&info); err != nil {
		return err
	}
	if host == "" || info.System.Hostname != host {
		return fmt.Errorf("another server is there: its host name is %q, not %q", info.System.Hostname, host)
	}
	return nil
}
