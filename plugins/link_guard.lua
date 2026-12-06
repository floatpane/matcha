-- link_guard.lua
-- Checks every link in the email you open and adds a tidy link report below
-- the message. Flags the classic phishing tricks: link text that shows one
-- site but goes to another, raw IP addresses, look-alike (punycode) domains,
-- hidden "user@" prefixes, URL shorteners, and unencrypted http links.

local matcha = require("matcha")

local cfg = matcha.settings({
    banner = {
        type        = "boolean",
        default     = true,
        label       = "Warning banner",
        description = "Show a warning above the message when a link looks dangerous.",
    },
    show_clean = {
        type        = "boolean",
        default     = true,
        label       = "Report clean emails",
        description = "Show the link report even when no link was flagged.",
    },
    max_hosts = {
        type        = "number",
        default     = 6,
        label       = "Safe sites listed",
        description = "How many unflagged sites to list before collapsing the rest.",
    },
})

local SHORTENERS = {
    ["bit.ly"] = true, ["t.co"] = true, ["tinyurl.com"] = true, ["goo.gl"] = true,
    ["ow.ly"] = true, ["is.gd"] = true, ["buff.ly"] = true, ["rebrand.ly"] = true,
    ["cutt.ly"] = true, ["shorturl.at"] = true, ["rb.gy"] = true, ["tiny.cc"] = true,
}

-- Link text like "README.md" or "report.pdf" is a filename, not a domain.
local FILE_EXT = {}
for ext in ("md html htm pdf txt js ts go py rs lua json csv png jpg jpeg gif svg zip doc docx xls xlsx ppt pptx ics"):gmatch("%a+") do
    FILE_EXT[ext] = true
end

local DANGER, WARN, OK = 3, 2, 1

local function decode(s)
    return (s:gsub("&amp;", "&"):gsub("&#x2F;", "/"):gsub("&#47;", "/"))
end

local function trim(s)
    return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

-- ponytail: naive registrable domain (last two labels, three for "co.uk"
-- style suffixes); swap in a public-suffix list if false matches show up.
local function base_domain(host)
    local labels = {}
    for l in host:gmatch("[^%.]+") do labels[#labels + 1] = l end
    local n = #labels
    if n < 2 then return host end
    local take = (#labels[n] == 2 and #labels[n - 1] <= 3 and n >= 3) and 3 or 2
    return table.concat(labels, ".", n - take + 1, n)
end

local function inspect(href, text)
    local scheme, authority = href:match("^(%a[%w+.-]*)://([^/?#]+)")
    if not scheme then return nil end
    scheme = scheme:lower()
    if scheme ~= "http" and scheme ~= "https" then return nil end

    local host = authority:gsub("^.*@", ""):gsub(":%d+$", ""):lower()
    local level, reason = OK, nil
    local function flag(l, r)
        if l > level then level, reason = l, r end
    end

    if authority:find("@", 1, true) then flag(DANGER, "hides its real destination behind \"user@\"") end
    if host:match("^%d+%.%d+%.%d+%.%d+$") then flag(DANGER, "points to a raw IP address") end
    if host:find("xn--", 1, true) then flag(DANGER, "uses look-alike characters (punycode)") end

    local shown = text and (text:match("^https?://([^/%s]+)") or text:match("^([%w%-%.]+%.%a%a+)/?[^%s]*$"))
    if shown then
        shown = shown:lower():gsub("^www%.", "")
        if not FILE_EXT[shown:match("%.(%a+)$")] and base_domain(shown) ~= base_domain(host) then
            flag(DANGER, "says " .. shown .. " but goes elsewhere")
        end
    end

    if SHORTENERS[host] then flag(WARN, "shortened link hides where it goes") end
    if scheme == "http" then flag(WARN, "not encrypted (http)") end

    return host, level, reason
end

local function collect(raw)
    local links = {}
    for attrs, inner in raw:gmatch("<[aA]%s([^>]-)>(.-)</[aA]%s*>") do
        local href = attrs:match('[hH][rR][eE][fF]%s*=%s*"([^"]*)"')
            or attrs:match("[hH][rR][eE][fF]%s*=%s*'([^']*)'")
            or attrs:match("[hH][rR][eE][fF]%s*=%s*([^%s>]+)")
        if href then
            local text = trim(decode(inner:gsub("<[^>]*>", "")))
            links[#links + 1] = { href = trim(decode(href)), text = text ~= "" and text or nil }
        end
    end
    if #links == 0 then
        for url in raw:gmatch("https?://[^%s<>\"'%)%]]+") do
            links[#links + 1] = { href = decode(url):gsub("[%.,;:!%?]+$", "") }
        end
    end
    return links
end

local function report(links)
    local hosts, order = {}, {}
    for _, link in ipairs(links) do
        local host, level, reason = inspect(link.href, link.text)
        if host then
            local h = hosts[host]
            if not h then
                h = { host = host, count = 0, level = OK }
                hosts[host] = h
                order[#order + 1] = h
            end
            h.count = h.count + 1
            if level > h.level then h.level, h.reason = level, reason end
        end
    end
    table.sort(order, function(a, b)
        if a.level ~= b.level then return a.level > b.level end
        if a.count ~= b.count then return a.count > b.count end
        return a.host < b.host
    end)
    return order
end

local ICON = {
    [DANGER] = matcha.style("✗", { color = "196", bold = true }),
    [WARN]   = matcha.style("!", { color = "208", bold = true }),
    [OK]     = matcha.style("✓", { color = "42" }),
}

matcha.on("email_body_render", function(_, rendered, raw)
    local order = report(collect(raw))
    if #order == 0 then return nil end

    local flagged, danger, width = 0, false, 0
    for _, h in ipairs(order) do
        if h.level > OK then flagged = flagged + 1 end
        if h.level == DANGER then danger = true end
        if #h.host > width then width = #h.host end
    end
    if flagged == 0 and not cfg.show_clean then return nil end
    width = math.min(width, 40)

    local title = string.format(" Links · %d site%s · ", #order, #order == 1 and "" or "s")
    local verdict = flagged == 0
        and matcha.style("all clear ", { color = "42", bold = true })
        or matcha.style(flagged .. " flagged ", { color = danger and "196" or "208", bold = true })
    local lines = {
        "",
        matcha.style("───", { color = "240" }) .. matcha.style(title, { color = "245" }) .. verdict
            .. matcha.style(string.rep("─", 12), { color = "240" }),
    }

    local shown_ok, hidden_ok = 0, 0
    for _, h in ipairs(order) do
        if h.level == OK and shown_ok >= cfg.max_hosts then
            hidden_ok = hidden_ok + 1
        else
            if h.level == OK then shown_ok = shown_ok + 1 end
            local name = #h.host > width and h.host:sub(1, width - 1) .. "…" or h.host
            local pad = string.rep(" ", width - #name + 2)
            local detail = h.level == OK
                and matcha.style(h.count > 1 and ("×" .. h.count) or "", { color = "240" })
                or matcha.style(h.reason, { color = h.level == DANGER and "196" or "208" })
            local host_style = h.level == DANGER and { color = "196", bold = true } or { color = "#9BC4FF" }
            lines[#lines + 1] = "  " .. ICON[h.level] .. " " .. matcha.style(name, host_style) .. pad .. detail
        end
    end
    if hidden_ok > 0 then
        lines[#lines + 1] = matcha.style(string.format("    + %d more safe site%s", hidden_ok, hidden_ok == 1 and "" or "s"), { color = "240", italic = true })
    end

    local out = rendered .. "\n" .. table.concat(lines, "\n")
    if danger and cfg.banner then
        out = matcha.style(" ✗ CAUTION ", { bg = "196", color = "#FFFFFF", bold = true })
            .. matcha.style("  Some links in this email may not go where they claim. See the link report below.", { color = "196" })
            .. "\n\n" .. out
    end
    return out
end)
