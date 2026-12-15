package main

import (
    "context"
    "errors"
    "log"
    "sync"
    "time"

    "github.com/emersion/go-imap/v2/imapclient"
)

const IMAPIdleTimeout = 2 * time.Minute

var ErrIMAPPoolClosed = errors.New("IMAP pool is closed")

type IdleIMAPClient struct {
    Client     *imapclient.Client
    ReleasedAt time.Time
}

type IMAPPool struct {
    config IMAPConfig

    idle  []IdleIMAPClient
    slots chan struct{}

    mutex sync.Mutex
    done  chan struct{}
    closed bool
}

func NewIMAPPool(
    config IMAPConfig,
    maxConnections int,
) *IMAPPool {

    if maxConnections <= 0 {
        panic("IMAP pool capacity must be positive")
    }

    return &IMAPPool{
        config: config,

        idle: make(
            []IdleIMAPClient,
            0,
            maxConnections,
        ),

        slots: make(
            chan struct{},
            maxConnections,
        ),

        done: make(chan struct{}),
    }
}

func (p *IMAPPool) Acquire(
    ctx context.Context,
) (*imapclient.Client, error) {

    defer LogDuration("IMAPPool.Acquire", time.Now())

    // Reserve a connection slot.
    select {

    case <-ctx.Done():

        return nil, ctx.Err()

    case <-p.done:

        return nil, ErrIMAPPoolClosed

    case p.slots <- struct{}{}:

    }

    acquired := false

    // Release the reserved slot if acquisition fails.
    defer func() {

        if !acquired {
            <-p.slots
        }

    }()

    var client *imapclient.Client

    for {

        p.mutex.Lock()

        if p.closed {

            p.mutex.Unlock()
            return nil, ErrIMAPPoolClosed
        }

        n := len(p.idle)

        // No available connection.
        if n == 0 {

            p.mutex.Unlock()
            break
        }

        // Retrieve the most recently released connection.
        entry := p.idle[n-1]

        p.idle[n-1] = IdleIMAPClient{}
        p.idle = p.idle[:n-1]

        p.mutex.Unlock()

        // Discard expired connections.
        if time.Since(entry.ReleasedAt) > IMAPIdleTimeout {

            entry.Client.Close()
            continue
        }

        // Discard connections known to be closed.
        select {

        case <-entry.Client.Closed():

            entry.Client.Close()
            continue

        default:

            client = entry.Client
        }

        break
    }

    if err := ctx.Err(); err != nil {

        if client != nil {
            client.Close()
        }

        return nil, err
    }

    // Create a connection only when necessary.
    if client == nil {

        connected, err := ConnectIMAP(p.config)

        if err != nil {
            return nil, err
        }

        client = connected

        log.Println("[IMAP POOL] New connection")

    } else {

        log.Println("[IMAP POOL] Reusing connection")
    }

    // Verify that the pool has not shut down while connecting.
    select {

    case <-p.done:

        client.Close()
        return nil, ErrIMAPPoolClosed

    default:
    }

    if err := ctx.Err(); err != nil {

        client.Close()
        return nil, err
    }

    acquired = true

    return client, nil
}

func (p *IMAPPool) Release(
    client *imapclient.Client,
    reusable bool,
) {

    // Free the semaphore slot when Release returns.
    defer func() {

        <-p.slots

    }()

    if client == nil {
        return
    }

    if !reusable {

        client.Close()
        return
    }

    select {

    case <-client.Closed():

        client.Close()
        return

    default:
    }

    p.mutex.Lock()

    if p.closed {

        p.mutex.Unlock()

        client.Close()
        return
    }

    p.idle = append(
        p.idle,
        IdleIMAPClient{
            Client:     client,
            ReleasedAt: time.Now(),
        },
    )

    p.mutex.Unlock()
}

func (p *IMAPPool) Close() {

    p.mutex.Lock()

    if p.closed {

        p.mutex.Unlock()
        return
    }

    p.closed = true

    close(p.done)

    idle := p.idle
    p.idle = nil

    p.mutex.Unlock()

    for _, entry := range idle {

        entry.Client.Close()
    }
}






