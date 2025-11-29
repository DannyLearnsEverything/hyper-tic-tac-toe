package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/template/html/v2"
)

var (
	ErrGameNotFound = errors.New("Game not found")
	serverStartedAt = time.Now().UTC()
	gameStorage     = GameStorage{
		nextId: 1,
		games:  make(map[string]*Game),
	}
)

type Position struct {
	I int
	J int
}

type Game struct {
	mu       sync.RWMutex
	id       string
	grid     [5][5]string
	lastMove *Position
	watchers map[chan *Game]struct{}
	isFull   bool
}

func (g *Game) IsFull() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.isFull
}

func (g *Game) MarkFull() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.isFull = true
	for w := range g.watchers {
		w <- g
	}
}

func (g *Game) Move(player string, move Position) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.grid[move.I][move.J] != "" {
		return false
	}

	lastPlayer := "O"
	if g.lastMove != nil {
		lastPlayer = g.grid[g.lastMove.I][g.lastMove.J]
	}
	if player == lastPlayer {
		return false
	}

	g.grid[move.I][move.J] = player
	g.lastMove = &move
	for w := range g.watchers {
		w <- g
	}
	return true
}

func (g *Game) Watch(c chan *Game) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.watchers[c] = struct{}{}
}

func (g *Game) Unwatch(c chan *Game) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.watchers, c)
}

func GenerateWinGroups() [12][5]Position {
	var winGroups [12][5]Position

	for i := range 5 {
		for j := range 5 {
			p := Position{i, j}
			winGroups[i][j] = p
			winGroups[j+5][i] = p
			if i == j {
				winGroups[10][i] = p
			}
			if i+j == 4 {
				winGroups[11][i] = p
			}
		}
	}

	return winGroups
}

func (g *Game) ToViewModel(player string) *GameViewModel {

	winGroups := GenerateWinGroups()

	// Analyze
	var groupOwner [12]string
	winner := ""
	someAlive := false // pessimism
	winningGroups := make(map[int]struct{})
	for w, winGroup := range winGroups {
		groupMetric := 1
		for _, pos := range winGroup {
			value := g.grid[pos.I][pos.J]
			if value == "X" {
				groupMetric *= 2
			}
			if value == "O" {
				groupMetric *= 3
			}
		}
		xHasOne := groupMetric%2 == 0
		oHasOne := groupMetric%3 == 0

		if xHasOne && oHasOne {
			groupOwner[w] = "D" // D for draw/dead
			continue
		}

		someAlive = true

		xHasTwo := groupMetric%4 == 0
		if xHasTwo {
			groupOwner[w] = "X" // D for draw/dead
		}

		oHasTwo := groupMetric%9 == 0
		if oHasTwo {
			groupOwner[w] = "O" // D for draw/dead
		}

		xWin := groupMetric == 32 // 2^5
		if xWin {
			if winner == "" {
				winner = "X"
			}
			if winner == "O" {
				continue // Shouldn't be possible
			}
			winningGroups[w] = struct{}{}
		}

		oWin := groupMetric == 243 // 3^5
		if oWin {
			if winner == "" {
				winner = "O"
			}
			if winner == "X" {
				continue // Shouldn't be possible
			}
			winningGroups[w] = struct{}{}
		}
	}

	var grid [5][5]CellViewModel
	for i := range 5 {
		for j := range 5 {
			value := g.grid[i][j]

			groups := make(map[int]struct{})
			groups[i] = struct{}{}
			groups[j+5] = struct{}{}
			if i == j {
				groups[10] = struct{}{}
			}
			if i+j == 4 {
				groups[11] = struct{}{}
			}

			justPlayed := false
			if g.lastMove != nil {
				justPlayed = g.lastMove.I == i && g.lastMove.J == j
			}

			highlight := ""
			if value != "" {
				highlight = "absent" // pessimism
				for w := range groups {
					if _, inWinningGroup := winningGroups[w]; inWinningGroup {
						justPlayed = true // Flip animation on win
						highlight = "correct"
						break
					}

					// If the current player owns any group, that cell is alive
					if value == player && player == groupOwner[w] {
						highlight = "present"
					}
				}
			}

			grid[i][j] = CellViewModel{
				Value:      g.grid[i][j],
				JustPlayed: justPlayed,
				Highlight:  highlight,
			}
		}
	}

	currentPlayer := "X"
	if g.lastMove != nil {
		lastPlayer := g.grid[g.lastMove.I][g.lastMove.J]
		if lastPlayer == "X" {
			currentPlayer = "O"
		}
	}

	gameOver := !someAlive || winner != ""

	return &GameViewModel{
		ID:            g.id,
		Grid:          grid,
		CurrentPlayer: currentPlayer,
		IsPlayerTurn:  player == currentPlayer,
		GameOver:      gameOver,
		Winner:        winner,
	}
}

type GameStorage struct {
	nextId  int
	idMutex sync.RWMutex
	games   map[string]*Game
}

func (gs *GameStorage) Get(id string) (*Game, error) {
	gs.idMutex.RLock()
	defer gs.idMutex.RUnlock()
	game, ok := gs.games[id]
	if !ok {
		return nil, ErrGameNotFound
	}
	return game, nil
}

func (gs *GameStorage) NewGame() *Game {
	gs.idMutex.Lock()
	defer gs.idMutex.Unlock()
	next := gs.nextId
	gs.nextId++
	id := strconv.Itoa(next)
	game := Game{
		id:       id,
		lastMove: nil,
		watchers: make(map[chan *Game]struct{}),
	}
	for r := range 5 {
		for c := range 5 {
			game.grid[r][c] = ""
		}
	}
	gameStorage.games[id] = &game
	return &game
}

func GetCookieName(id string) string {
	return fmt.Sprintf("hyper-tic-tac-toe-%d-%s", serverStartedAt.Unix(), id)
}

func main() {
	engine := html.New("./views", ".tmpl")

	app := fiber.New(fiber.Config{
		Views: engine,
	})

	app.Get("/", func(c *fiber.Ctx) error {
		id := gameStorage.NewGame().ToViewModel("X").ID
		c.Cookie(&fiber.Cookie{
			Name:   GetCookieName(id),
			Value:  "X",
			MaxAge: 8 * 60 * 60,
		})
		return c.Redirect(fmt.Sprintf("/games/%s", id))
	})

	app.Get("/games/:id", func(c *fiber.Ctx) error {
		id := c.Params("id")
		cookieName := GetCookieName(id)
		player := c.Cookies(cookieName, "")

		game, err := gameStorage.Get(id)
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}

		// Handle second player join
		if !game.IsFull() && player == "" {
			player = "O"
			c.Cookie(&fiber.Cookie{
				Name:   cookieName,
				Value:  "O",
				MaxAge: 8 * 60 * 60,
			})
			game.MarkFull()
		}

		// If player is still "", kick `em
		if player == "" {
			return c.SendStatus(fiber.StatusUnauthorized)
		}

		return c.Render("index", game.ToViewModel(player))
	})

	app.Get("/games/:id/updates", func(c *fiber.Ctx) error {
		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")

		id := c.Params("id")
		cookieName := GetCookieName(id)
		player := c.Cookies(cookieName, "")

		if player != "X" && player != "O" {
			return c.SendStatus(fiber.StatusUnauthorized)
		}

		game, err := gameStorage.Get(id)
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}

		watcher := make(chan *Game)
		game.Watch(watcher)

		notify := c.Context().Done()
		c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
			for {
				select {
				case game := <-watcher:
					buf := new(bytes.Buffer)
					err := engine.Render(buf, "shell", game.ToViewModel(player))
					if err != nil {
						log.Printf("Failed to render shell: %v\n", err)
						return
					}
					html := strings.ReplaceAll(buf.String(), "\n", "")
					fmt.Fprintf(w, "event: datastar-patch-elements\n")
					fmt.Fprintf(w, "data: elements %s\n\n", html)
					if err := w.Flush(); err != nil {
						game.Unwatch(watcher)
						return
					}
				case <-notify:
					game.Unwatch(watcher)
					return
				}
			}
		})
		return nil
	})

	app.Put("/games/:id/tiles/:i/:j/", func(c *fiber.Ctx) error {
		id := c.Params("id")
		cookieName := GetCookieName(id)
		player := c.Cookies(cookieName, "")

		if player != "X" && player != "O" {
			return c.SendStatus(fiber.StatusUnauthorized)
		}

		i, err := strconv.Atoi(c.Params("i"))
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}
		j, err := strconv.Atoi(c.Params("j"))
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}

		game, err := gameStorage.Get(id)
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}

		game.Move(player, Position{
			I: i,
			J: j,
		})

		return c.SendStatus(fiber.StatusNoContent)
	})

	// Start the server on port 3000
	log.Fatal(app.Listen(":3000"))
}

type CellViewModel struct {
	Value      string // "", "X", or "O"
	Highlight  string // "correct", "present", "absent" or "" for Wordle-like styling
	JustPlayed bool   // triggers flip animation
}

type GameViewModel struct {
	ID            string
	Grid          [5][5]CellViewModel // always 5x5
	CurrentPlayer string              // "X" or "O"
	IsPlayerTurn  bool
	GameOver      bool
	Winner        string // "X", "O", "Draw", or ""
}
