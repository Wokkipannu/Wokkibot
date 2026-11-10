package database

import (
	"database/sql"
	"fmt"
	"log"
	"sync"

	_ "github.com/tursodatabase/libsql-client-go/libsql"
	_ "modernc.org/sqlite"
)

var (
	db     *sql.DB
	dbOnce sync.Once
)

type Config struct {
	DatabaseURL string
}

func Initialize(cfg Config) error {
	var err error
	dbOnce.Do(func() {
		db, err = sql.Open("libsql", cfg.DatabaseURL)
		if err != nil {
			log.Printf("Failed to create database client: %v", err)
			return
		}

		if err = db.Ping(); err != nil {
			log.Printf("Failed to ping database: %v", err)
			return
		}

		err = initializeSchema()
		if err != nil {
			log.Printf("Failed to initialize schema: %v", err)
			return
		}

		err = runMigrations()
		if err != nil {
			log.Printf("Failed to run migrations: %v", err)
			return
		}
	})
	return err
}

func GetDB() *sql.DB {
	return db
}

func Close() error {
	if db != nil {
		return db.Close()
	}
	return nil
}

func initializeSchema() error {
	schemas := []string{
		`CREATE TABLE IF NOT EXISTS migrations (
    	version INTEGER PRIMARY KEY,
    	applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS custom_commands (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			guild_id TEXT NOT NULL,
			prefix TEXT NOT NULL,
			name TEXT NOT NULL,
			description TEXT NOT NULL,
			output TEXT NOT NULL,
			author TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS friday_clips (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			url TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS guilds (
			id TEXT PRIMARY KEY,
			trivia_token TEXT,
			convert_x_links BOOLEAN DEFAULT TRUE,
			x_links_domain TEXT DEFAULT 'fixupx.com'
		)`,
		`CREATE TABLE IF NOT EXISTS pizza_toppings (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS reminders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id TEXT NOT NULL,
			channel_id TEXT NOT NULL,
			guild_id TEXT NOT NULL,
			message TEXT NOT NULL,
			remind_at DATETIME NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS names (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE
		)`,
		`CREATE TABLE IF NOT EXISTS statistics (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			video_downloads INTEGER DEFAULT 0,
			names_given INTEGER DEFAULT 0,
			songs_played INTEGER DEFAULT 0,
			pizzas_generated INTEGER DEFAULT 0,
			coins_flipped INTEGER DEFAULT 0,
			dice_rolled INTEGER DEFAULT 0,
			trivia_games_played INTEGER DEFAULT 0,
			trivia_games_won INTEGER DEFAULT 0,
			trivia_games_lost INTEGER DEFAULT 0
		)`,
	}

	for _, schema := range schemas {
		_, err := db.Exec(schema)
		if err != nil {
			return fmt.Errorf("failed to create schema: %v", err)
		}
	}

	return nil
}
