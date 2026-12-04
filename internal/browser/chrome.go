package browser

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

// chrome renders with chromedp over one shared allocator. Tabs are bounded by
// a semaphore so a burst of profile jobs cannot fork dozens of browsers.
type chrome struct {
	cfg      Config
	allocCtx context.Context
	cancel   context.CancelFunc
	sem      semaphore
	once     sync.Once
	initErr  error
}

func newChrome(cfg Config) (*chrome, error) {
	return &chrome{cfg: cfg, sem: newSemaphore(2)}, nil
}

// init lazily starts the allocator so a dead Chrome is detected on first use
// rather than crashing boot.
func (c *chrome) init() error {
	c.once.Do(func() {
		if c.cfg.CDPURL != "" {
			c.allocCtx, c.cancel = remote.NewAllocator(context.Background(), c.cfg.CDPURL)
			return
		}
		if c.cfg.ChromeBin == "" {
			c.initErr = errors.New("no chrome binary")
			return
		}
		opts := append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(c.cfg.ChromeBin),
			chromedp.NoSandbox,
			chromedp.Flag("disable-dev-shm-usage", true),
			chromedp.Flag("disable-gpu", true),
			chromedp.Flag("disable-extensions", true),
			chromedp.Flag("blink-settings", "imagesEnabled=false"),
			chromedp.Flag("disable-background-networking", true),
			chromedp.Flag("disable-sync", true),
			chromedp.Flag("no-first-run", true),
			chromedp.Flag("mute-audio", true),
		)
		if c.cfg.Headless {
			opts = append(opts, chromedp.Headless)
		}
		c.allocCtx, c.cancel = chromedp.NewExecAllocator(context.Background(), opts...)
	})
	return c.initErr
}

func (c *chrome) Available() bool { return c.init() == nil }

func (c *chrome) Name() string {
	if c.cfg.CDPURL != "" {
		return "chrome (remote " + c.cfg.CDPURL + ")"
	}
	return "chrome"
}

// Render loads the page, waits for the DOM to settle, then returns the markup.
//
// ponytail: the settle wait is a fixed 1.2 s rather than a network-idle
// observer, because SPA pages poll forever. Raise it if profile output starts
// truncating.
func (c *chrome) Render(ctx context.Context, rawURL string, opts Options) (Page, error) {
	if err := c.init(); err != nil {
		return Page{}, err
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	if err := c.sem.acquire(ctx); err != nil {
		return Page{}, err
	}
	defer c.sem.release()

	runCtx, cancelRun := context.WithTimeout(ctx, timeout)
	defer cancelRun()

	tabCtx, cancelTab := chromedp.NewContext(c.allocCtx)
	defer cancelTab()

	var html, title string
	err := chromedp.Do(tabCtx,
		chromedp.Navigate(rawURL),
		chromedp.WaitReady(chromedp.CSS("body")),
		chromedp.Sleep(1200*time.Millisecond),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			var e error
			if title, e = chromedp.Run(ctx, chromedp.Title()); e != nil {
				return e
			}
			html, e = chromedp.Run(ctx, chromedp.OuterHTML(chromedp.CSS("html")))
			return e
		}),
	)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return Page{}, fmt.Errorf("browser: timed out after %s", timeout)
		}
		return Page{}, fmt.Errorf("browser: %w", err)
	}
	if html == "" {
		return Page{}, errors.New("browser: empty document")
	}
	return Page{URL: rawURL, HTML: html, Title: title, Final: true}, nil
}
