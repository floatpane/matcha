-- meeting_join.lua
-- Finds video-call links (Zoom, Google Meet, Teams, Webex, Whereby, Jitsi)
-- buried in invites and pins a "Join" card with the link and passcode at the
-- top of the email.

local matcha = require("matcha")

local PROVIDERS = {
    { name = "Zoom",            match = "zoom%.us/[jwm]y?/" },
    { name = "Google Meet",     match = "^meet%.google%.com/%a+%-%a+%-%a+" },
    { name = "Microsoft Teams", match = "^teams%.microsoft%.com/l/meetup%-join" },
    { name = "Microsoft Teams", match = "^teams%.live%.com/meet" },
    { name = "Webex",           match = "webex%.com/meet" },
    { name = "Webex",           match = "webex%.com/join" },
    { name = "Webex",           match = "webex%.com/.*j%.php" },
    { name = "Whereby",         match = "^whereby%.com/[%w%-]+" },
    { name = "Jitsi",           match = "^meet%.jit%.si/[%w%-]+" },
}

local function provider(url)
    local rest = url:gsub("^https?://", ""):lower()
    for _, p in ipairs(PROVIDERS) do
        if rest:find(p.match) then return p.name end
    end
end

local function plain(raw)
    local s = raw:gsub("<[^>]*>", " "):gsub("&nbsp;", " ")
    return (s:gsub("%s+", " "))
end

matcha.on("email_body_render", function(_, rendered, raw)
    local found, seen = {}, {}
    for url in raw:gmatch("https?://[^%s<>\"']+") do
        url = url:gsub("&amp;", "&"):gsub("[%.,;:!%?%)]+$", "")
        local name = provider(url)
        if name and not seen[url] then
            seen[url] = true
            found[#found + 1] = { name = name, url = url }
        end
    end
    if #found == 0 then return nil end

    local text = plain(raw)
    local passcode = text:match("[Pp]ass[ck]ode:?%s*([%w]+)")
    local meeting_id = text:match("[Mm]eeting ID:?%s*([%d ]+%d)")

    local lines = {}
    for _, m in ipairs(found) do
        lines[#lines + 1] = matcha.style(" ▶ JOIN ", { bg = "42", color = "#000000", bold = true })
            .. "  " .. matcha.style(m.name, { bold = true })
        lines[#lines + 1] = "          " .. matcha.style(m.url, { color = "#9BC4FF" })
    end
    local extras = {}
    if meeting_id then extras[#extras + 1] = "Meeting ID " .. matcha.style(meeting_id, { bold = true }) end
    if passcode then extras[#extras + 1] = "Passcode " .. matcha.style(passcode, { bold = true }) end
    if #extras > 0 then
        lines[#lines + 1] = "          " .. matcha.style(table.concat(extras, "  ·  "), { color = "245" })
    end

    return table.concat(lines, "\n") .. "\n\n" .. rendered
end)
