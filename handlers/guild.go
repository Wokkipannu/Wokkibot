package handlers

import (
	"database/sql"
	"fmt"
	"log/slog"
	"wokkibot/database"
	"wokkibot/types"

	"github.com/disgoorg/snowflake/v2"
)

const DefaultXLinksDomain = "fixupx.com"

func LoadGuilds() (map[snowflake.ID]types.Guild, error) {
	db := database.GetDB()
	rows, err := db.Query("SELECT id, convert_x_links, x_links_domain FROM guilds")
	if err != nil {
		return nil, fmt.Errorf("failed to query guilds: %v", err)
	}
	defer rows.Close()

	guilds := make(map[snowflake.ID]types.Guild)
	for rows.Next() {
		var guild types.Guild
		var idStr string
		var xLinksDomain sql.NullString
		if err := rows.Scan(&idStr, &guild.ConvertXLinks, &xLinksDomain); err != nil {
			return nil, fmt.Errorf("failed to scan guild row: %v", err)
		}

		guild.XLinksDomain = DefaultXLinksDomain
		if xLinksDomain.Valid && xLinksDomain.String != "" {
			guild.XLinksDomain = xLinksDomain.String
		}

		guild.ID = snowflake.MustParse(idStr)

		guilds[guild.ID] = guild
	}

	return guilds, nil
}

func (h *Handler) EnsureGuildExists(guildID snowflake.ID) {
	if _, exists := h.Guilds[guildID]; !exists {
		h.Guilds[guildID] = types.Guild{
			ID:            guildID,
			ConvertXLinks: true,
			XLinksDomain:  DefaultXLinksDomain,
		}

		db := database.GetDB()
		_, err := db.Exec("INSERT INTO guilds (id, convert_x_links) VALUES (?, ?) ON CONFLICT(id) DO NOTHING",
			guildID.String(), true)
		if err != nil {
			slog.Error("Failed to create default guild settings", "guild_id", guildID, "error", err)
		}
	}
}

func (h *Handler) ToggleGuildXLinks(guildID snowflake.ID, enabled bool) {
	if guildID != 0 {
		h.EnsureGuildExists(guildID)
	}

	db := database.GetDB()

	guild, exists := h.Guilds[guildID]
	if !exists {
		return
	}

	guild.ConvertXLinks = enabled
	h.Guilds[guildID] = guild

	_, err := db.Exec("UPDATE guilds SET convert_x_links = $1 WHERE id = $2", enabled, guildID)
	if err != nil {
		slog.Error("error toggling guild x links", slog.Any("err", err))
	}
}

func (h *Handler) SetGuildXLinksDomain(guildID snowflake.ID, domain string) error {
	if guildID != 0 {
		h.EnsureGuildExists(guildID)
	}

	db := database.GetDB()

	guild, exists := h.Guilds[guildID]
	if !exists {
		return fmt.Errorf("guild not found")
	}

	_, err := db.Exec("UPDATE guilds SET x_links_domain = $1 WHERE id = $2", domain, guildID)
	if err != nil {
		slog.Error("error setting guild x links domain", slog.Any("err", err))
		return err
	}

	guild.XLinksDomain = domain
	h.Guilds[guildID] = guild

	return nil
}
