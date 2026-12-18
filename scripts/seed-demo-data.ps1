# ============================================================
# seed-demo-data.ps1  —  populates myPresence with demo data
# Fully self-contained: works on a fresh container with only
# the built-in admin/admin account.
# Run: pwsh -File scripts\seed-demo-data.ps1
# ============================================================

param(
    [string]$BaseUrl = "http://localhost:8080"
)

$Base = $BaseUrl.TrimEnd("/")

# ── Login ─────────────────────────────────────────────────────────────────────
Write-Host "Logging in..."
$wr = [System.Net.WebRequest]::Create("$Base/login")
$wr.Method = "POST"; $wr.ContentType = "application/x-www-form-urlencoded"; $wr.AllowAutoRedirect = $false
$bd = [System.Text.Encoding]::UTF8.GetBytes("username=admin&password=admin")
$wr.ContentLength = $bd.Length; $st = $wr.GetRequestStream(); $st.Write($bd, 0, $bd.Length); $st.Close()
$re = $wr.GetResponse()
$sc = (($re.Headers["Set-Cookie"]) -split ";")[0]
$re.Close()
Write-Host "  Session: $($sc.Substring(0,30))..."

$jh = @{ Cookie = $sc; "Content-Type" = "application/json" }

# ── Date references (all seeding is relative to today) ───────────────────────
$Now = Get-Date
$CurYear = $Now.Year
# Three completed months used for presences and time declarations
$m1 = $Now.AddMonths(-1)   # last month
$m2 = $Now.AddMonths(-2)   # detailed-pattern month
$m3 = $Now.AddMonths(-3)   # simple-pattern month
# Helper: last day of a given month
function Get-LastDay ($year, $month) { [DateTime]::new($year, $month, [DateTime]::DaysInMonth($year, $month)).ToString("yyyy-MM-dd") }
function Get-FirstDay ($year, $month) { "$year-$('{0:D2}' -f $month)-01" }

# ── Helpers ───────────────────────────────────────────────────────────────────
function PostJSON ($url, $obj) {
    $body = $obj | ConvertTo-Json -Compress -Depth 10
    try { return Invoke-RestMethod $url -Method POST -Headers $jh -Body $body }
    catch { $m = $_.ErrorDetails.Message; if (-not $m) { $m = $_.Exception.Message }; Write-Warning "  POST $url -> $m"; return $null }
}
function PutJSON ($url, $obj) {
    $body = $obj | ConvertTo-Json -Compress -Depth 10
    try { Invoke-RestMethod $url -Method PUT -Headers $jh -Body $body | Out-Null }
    catch { Write-Warning "  PUT $url -> $($_.Exception.Message)" }
}
function SetPresences ([int]$uid, [string[]]$dates, [int]$statusId) {
    if (-not $dates -or $dates.Count -eq 0) { return }
    PostJSON "$Base/api/presences" @{ user_id = $uid; dates = @($dates); status_id = $statusId; half = "full" } | Out-Null
}
function Get-Weekdays ($year, $month) {
    $d = [DateTime]::new($year, $month, 1); $days = @()
    while ($d.Month -eq $month) {
        if ($d.DayOfWeek -notin 'Saturday', 'Sunday') { $days += $d.ToString("yyyy-MM-dd") }
        $d = $d.AddDays(1)
    }
    return $days
}
function LoginAs ([hashtable]$account) {
    $wr = [System.Net.WebRequest]::Create("$Base/login")
    $wr.Method = "POST"; $wr.ContentType = "application/x-www-form-urlencoded"; $wr.AllowAutoRedirect = $false
    $bd = [System.Text.Encoding]::UTF8.GetBytes("username=$($account.email)&password=$($account.password)")
    $wr.ContentLength = $bd.Length; $st = $wr.GetRequestStream(); $st.Write($bd, 0, $bd.Length); $st.Close()
    try { $re = $wr.GetResponse() } catch { $re = $_.Exception.Response }
    $c = (($re.Headers["Set-Cookie"]) -split ";")[0]
    $re.Close()
    return @{ Cookie = $c; "Content-Type" = "application/json" }
}

# ── Status IDs (auto-seeded at startup) ──────────────────────────────────────
$SITE = 1; $REMOTE = 2; $TRIP = 3; $LEAVE = 4; $SICK = 5; $TRAINING = 6

# ── 1. Create users ───────────────────────────────────────────────────────────
Write-Host "`nCreating users..."
$users = @(
    @{ email = "alice.martin@corp.local"; name = "Alice Martin"; password = "demo1234"; role = "team_manager"; site = "Paris - WW HQ" },
    @{ email = "bob.dupont@corp.local"; name = "Bob Dupont"; password = "demo1234"; role = "basic"; site = "Paris - WW HQ" },
    @{ email = "claire.leroy@corp.local"; name = "Claire Leroy"; password = "demo1234"; role = "basic"; site = "Paris - WW HQ" },
    @{ email = "david.simon@corp.local"; name = "David Simon"; password = "demo1234"; role = "basic"; site = "Strasbourg - Logistic site" },
    @{ email = "emma.garcia@corp.local"; name = "Emma Garcia"; password = "demo1234"; role = "activity_viewer"; site = "Paris - WW HQ" },
    @{ email = "felix.nguyen@corp.local"; name = "Felix Nguyen"; password = "demo1234"; role = "basic"; site = "Tunis - Regional hub" },
    @{ email = "grace.chen@corp.local"; name = "Grace Chen"; password = "demo1234"; role = "basic"; site = "Paris - WW HQ" },
    @{ email = "hugo.moreau@corp.local"; name = "Hugo Moreau"; password = "demo1234"; role = "basic"; site = "Strasbourg - Logistic site" },
    @{ email = "iris.blanc@corp.local"; name = "Iris Blanc"; password = "demo1234"; role = "basic"; site = "Tunis - Regional hub" },
    @{ email = "julien.roux@corp.local"; name = "Julien Roux"; password = "demo1234"; role = "basic"; site = "Lyon - Coworking site" },
    @{ email = "bertrand.perrin@corp.local"; name = "Bertrand Perrin (EXTERNE)"; password = "demo1234"; role = "basic"; site = "Paris - WW HQ" }
)
$userIDs = @{}
$userIDs["admin"] = 1
foreach ($userItem in $users) {
    $r = PostJSON "$Base/admin/users" @{ email = $userItem.email; name = $userItem.name; password = $userItem.password }
    if ($r -and $r.id) {
        $userIDs[$userItem.email] = [int]$r.id
        Write-Host "  '$($userItem.name)' id=$($r.id)"
        # Set roles (skip if basic — that's the default)
        if ($userItem.role -and $userItem.role -ne "basic") {
            $roleArray = @($userItem.role -split "," | ForEach-Object { $_.Trim() } | Where-Object { $_ -ne "" })
            PutJSON "$Base/api/users/$($r.id)/roles" @{ roles = $roleArray }
        }
    }
    else {
        Write-Warning "  Failed to create '$($userItem.name)' (may already exist)"
    }
}
# Resolve IDs for users that already existed
$existingUsers = Invoke-RestMethod "$Base/api/users" -Headers $jh -ErrorAction SilentlyContinue
if ($existingUsers) {
    foreach ($eu in $existingUsers) {
        if (-not $userIDs[$eu.email]) {
            $userIDs[$eu.email] = [int]$eu.id
            Write-Host "  '$($eu.name)' id=$($eu.id) (existing)"
        }
    }
}

# Shorthand IDs for the fixed demo cast
$U = @{
    admin  = $userIDs["admin"]
    alice  = if ($userIDs["alice.martin@corp.local"]) { $userIDs["alice.martin@corp.local"] } else { 2 }
    bob    = if ($userIDs["bob.dupont@corp.local"]) { $userIDs["bob.dupont@corp.local"] }   else { 3 }
    claire = if ($userIDs["claire.leroy@corp.local"]) { $userIDs["claire.leroy@corp.local"] } else { 4 }
    david  = if ($userIDs["david.simon@corp.local"]) { $userIDs["david.simon@corp.local"] }  else { 5 }
    emma   = if ($userIDs["emma.garcia@corp.local"]) { $userIDs["emma.garcia@corp.local"] }  else { 6 }
    felix  = if ($userIDs["felix.nguyen@corp.local"]) { $userIDs["felix.nguyen@corp.local"] } else { 7 }
    grace  = if ($userIDs["grace.chen@corp.local"]) { $userIDs["grace.chen@corp.local"] }   else { 8 }
    hugo   = if ($userIDs["hugo.moreau@corp.local"]) { $userIDs["hugo.moreau@corp.local"] }  else { 9 }
    iris     = if ($userIDs["iris.blanc@corp.local"]) { $userIDs["iris.blanc@corp.local"] }   else { 10 }
    julien   = if ($userIDs["julien.roux@corp.local"]) { $userIDs["julien.roux@corp.local"] }  else { 11 }
    bertrand = if ($userIDs["bertrand.perrin@corp.local"]) { $userIDs["bertrand.perrin@corp.local"] } else { 12 }
}
$userCreds = @{
    "admin"    = @{ email = "admin"; password = "admin" }
    "alice"    = @{ email = "alice.martin@corp.local"; password = "demo1234" }
    "bob"      = @{ email = "bob.dupont@corp.local"; password = "demo1234" }
    "claire"   = @{ email = "claire.leroy@corp.local"; password = "demo1234" }
    "david"    = @{ email = "david.simon@corp.local"; password = "demo1234" }
    "emma"     = @{ email = "emma.garcia@corp.local"; password = "demo1234" }
    "felix"    = @{ email = "felix.nguyen@corp.local"; password = "demo1234" }
    "grace"    = @{ email = "grace.chen@corp.local"; password = "demo1234" }
    "hugo"     = @{ email = "hugo.moreau@corp.local"; password = "demo1234" }
    "iris"     = @{ email = "iris.blanc@corp.local"; password = "demo1234" }
    "julien"   = @{ email = "julien.roux@corp.local"; password = "demo1234" }
    "bertrand" = @{ email = "bertrand.perrin@corp.local"; password = "demo1234" }
}
Write-Host "  User IDs: admin=$($U.admin), alice=$($U.alice), bob=$($U.bob) ..."

# ── 2. Create holidays (Global, France, Morocco, Czech Republic for current year) ─────────────
Write-Host "`nCreating public holidays (Global, FR, MA, CZ $CurYear)..."
# Fixed holidays (month-day never changes)
$holidays = @(
    @{ date = "$CurYear-01-01"; name = "New Year's Day"; allow_imputed = $false; country_code = "" },
    @{ date = "$CurYear-05-01"; name = "Labour Day"; allow_imputed = $false; country_code = "" },
    @{ date = "$CurYear-05-08"; name = "Victory in Europe Day"; allow_imputed = $false; country_code = "FR, CZ" },
    @{ date = "$CurYear-07-14"; name = "Bastille Day"; allow_imputed = $false; country_code = "FR" },
    @{ date = "$CurYear-07-30"; name = "Throne Day (Morocco)"; allow_imputed = $false; country_code = "MA" },
    @{ date = "$CurYear-08-15"; name = "Assumption Day"; allow_imputed = $false; country_code = "FR" },
    @{ date = "$CurYear-09-28"; name = "St Wenceslas Day (Czech)"; allow_imputed = $false; country_code = "CZ" },
    @{ date = "$CurYear-10-28"; name = "Independence Day (Czech)"; allow_imputed = $false; country_code = "CZ" },
    @{ date = "$CurYear-11-01"; name = "All Saints' Day"; allow_imputed = $false; country_code = "FR" },
    @{ date = "$CurYear-11-06"; name = "Green March (Morocco)"; allow_imputed = $false; country_code = "MA" },
    @{ date = "$CurYear-11-11"; name = "Armistice Day"; allow_imputed = $false; country_code = "FR, BE" },
    @{ date = "$CurYear-11-18"; name = "Independence Day (Morocco)"; allow_imputed = $false; country_code = "MA" },
    @{ date = "$CurYear-12-25"; name = "Christmas Day"; allow_imputed = $false; country_code = "" }
)
foreach ($h in $holidays) {
    $r = PostJSON "$Base/admin/holidays" $h
    if ($r -and $r.id) { Write-Host "  '$($h.name)' [$($h.country_code)] id=$($r.id)" }
    else { Write-Warning "  '$($h.name)' may already exist" }
}
# Build lookup of non-imputable holiday dates per country ("FR", "MA", ...)
$nonImputedSet = @{}
$nonImputedByCountry = @{ "FR" = @{}; "MA" = @{}; "CZ" = @{} }
foreach ($h in $holidays) {
    if ($h.allow_imputed) { continue }
    $codes = @($h.country_code -split ',' | ForEach-Object { $_.Trim() } | Where-Object { $_ -ne "" })
    if ($codes.Count -eq 0 -or $codes -contains "FR") { $nonImputedSet[$h.date] = $true }
    foreach ($cc in $nonImputedByCountry.Keys) {
        if ($codes.Count -eq 0 -or $codes -contains $cc) { $nonImputedByCountry[$cc][$h.date] = $true }
    }
}

function Get-WorkingDays ($year, $month, [string]$countryCode = "FR") {
    $holSet = if ($nonImputedByCountry.ContainsKey($countryCode)) { $nonImputedByCountry[$countryCode] } else { $nonImputedSet }
    $d = [DateTime]::new($year, $month, 1); $days = @()
    while ($d.Month -eq $month) {
        $ds = $d.ToString("yyyy-MM-dd")
        if ($d.DayOfWeek -notin 'Saturday', 'Sunday' -and -not $holSet[$ds]) { $days += $ds }
        $d = $d.AddDays(1)
    }
    return $days
}

# ── 3. Create sites & floorplans ──────────────────────────────────────────────

Write-Host "`nCreating sites..."
$siteItems = @(
    @{ name = "Paris - WW HQ"; country_code = "FR"; not_corporate_site = $false; seats = 50 },
    @{ name = "Strasbourg - Logistic site"; country_code = "FR"; not_corporate_site = $false; seats = 20 },
    @{ name = "Tunis - Regional hub"; country_code = "MA"; not_corporate_site = $false; seats = 15 },
    @{ name = "Lyon - Coworking site"; country_code = "FR"; not_corporate_site = $true; seats = 10 }
)
$siteIDs = @{}

# Check existing sites first so we do NOT recreate them
$existSites = Invoke-RestMethod "$Base/api/admin/sites" -Headers $jh -ErrorAction SilentlyContinue
if ($existSites) {
    foreach ($es in $existSites) {
        if (-not $siteIDs[$es.name]) {
            $siteIDs[$es.name] = [int]$es.id
        }
        elseif ($siteItems | Where-Object { $_.name -eq $es.name }) {
            # Duplicate site with same name found from prior runs: clean it up
            try {
                Invoke-RestMethod "$Base/api/admin/sites/$($es.id)" -Method DELETE -Headers $jh -ErrorAction SilentlyContinue | Out-Null
                Write-Host "  Removed duplicate site '$($es.name)' id=$($es.id)"
            }
            catch {}
        }
    }
}

foreach ($si in $siteItems) {
    if ($siteIDs[$si.name]) {
        # Site already exists: do not recreate, update properties (including seats)
        $sid = $siteIDs[$si.name]
        $null = PutJSON "$Base/api/admin/sites/$sid" @{
            name               = $si.name
            country_code       = $si.country_code
            not_corporate_site = $si.not_corporate_site
            seats              = $si.seats
        }
        Write-Host "  Site '$($si.name)' [$($si.country_code)] seats=$($si.seats) id=$sid (existing)"
    }
    else {
        # Site does not exist: create it
        $r = PostJSON "$Base/admin/sites" $si
        if ($r -and $r.id) {
            $siteIDs[$si.name] = [int]$r.id
            Write-Host "  Site '$($si.name)' [$($si.country_code)] seats=$($si.seats) id=$($r.id) (created)"
        }
        else {
            Write-Warning "  Failed to create site '$($si.name)'"
        }
    }
}

$parisSiteId = if ($siteIDs["Paris - WW HQ"]) { $siteIDs["Paris - WW HQ"] } else { 0 }

# Helper: generate a simple fallback PNG if no local image is provided
function New-FloorplanPNG {
    Add-Type -AssemblyName System.Drawing -ErrorAction Stop
    $W = 900; $H = 600
    $bmp = [System.Drawing.Bitmap]::new($W, $H)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.Clear([System.Drawing.Color]::FromArgb(248, 250, 252))
    $wallPen = [System.Drawing.Pen]::new([System.Drawing.Color]::FromArgb(71, 85, 105), 4)
    $divPen = [System.Drawing.Pen]::new([System.Drawing.Color]::FromArgb(148, 163, 184), 2)
    $zoneFill = [System.Drawing.SolidBrush]::new([System.Drawing.Color]::FromArgb(226, 232, 240))
    $meetFill = [System.Drawing.SolidBrush]::new([System.Drawing.Color]::FromArgb(219, 234, 254))
    $corrFill = [System.Drawing.SolidBrush]::new([System.Drawing.Color]::FromArgb(241, 245, 249))
    $txtBrush = [System.Drawing.SolidBrush]::new([System.Drawing.Color]::FromArgb(71, 85, 105))
    $font = [System.Drawing.Font]::new("Arial", 11, [System.Drawing.FontStyle]::Bold)
    $fontSm = [System.Drawing.Font]::new("Arial", 9, [System.Drawing.FontStyle]::Regular)
    $g.DrawRectangle($wallPen, 10, 10, $W - 20, $H - 20)
    $g.FillRectangle($corrFill, 11, 270, $W - 22, 60)
    $g.DrawLine($divPen, 11, 270, $W - 11, 270); $g.DrawLine($divPen, 11, 330, $W - 11, 330)
    $g.DrawString("Corridor", $fontSm, $txtBrush, 400, 285)
    $g.FillRectangle($zoneFill, 11, 11, 430, 258); $g.DrawRectangle($divPen, 11, 11, 430, 258)
    $g.DrawString("Zone A — Open Space", $font, $txtBrush, 110, 120)
    $g.FillRectangle($zoneFill, 442, 11, 230, 258); $g.DrawRectangle($divPen, 442, 11, 230, 258)
    $g.DrawString("Zone B", $font, $txtBrush, 510, 120)
    $g.FillRectangle($meetFill, 673, 11, $W - 683, 258); $g.DrawRectangle($divPen, 673, 11, $W - 683, 258)
    $g.DrawString("Meeting", $font, $txtBrush, 720, 120)
    foreach ($obj in @($g, $wallPen, $divPen, $zoneFill, $meetFill, $corrFill, $txtBrush, $font, $fontSm)) { $obj.Dispose() }
    $ms = [System.IO.MemoryStream]::new()
    $bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png); $bmp.Dispose()
    $bytes = $ms.ToArray(); $ms.Dispose(); return $bytes
}

# Helper: upload image bytes as multipart/form-data (with CSRF token)
function Send-FloorplanImage ($fpId, [byte[]]$imgBytes, [string]$filename = "floorplan.jpg", [string]$mime = "image/jpeg") {
    $csrfToken = ""
    try {
        $fpPage = Invoke-WebRequest "$Base/admin/floorplans" -Headers @{ Cookie = $sc } -UseBasicParsing -ErrorAction Stop
        if ($fpPage.Content -match "formData\.append\('csrf_token',\s*'([^']+)'\)" -or $fpPage.Content -match 'name="csrf_token"\s+value="([^"]+)"') {
            $csrfToken = $Matches[1]
        }
    }
    catch { Write-Warning "  Could not fetch CSRF token: $_" }

    $boundary = [System.Guid]::NewGuid().ToString("N")
    $ms = [System.IO.MemoryStream]::new()
    $sw = [System.IO.StreamWriter]::new($ms, [System.Text.Encoding]::ASCII)
    if ($csrfToken) {
        $sw.Write("--$boundary`r`nContent-Disposition: form-data; name=`"csrf_token`"`r`n`r`n$csrfToken`r`n")
    }
    $sw.Write("--$boundary`r`nContent-Disposition: form-data; name=`"image`"; filename=`"$filename`"`r`nContent-Type: $mime`r`n`r`n")
    $sw.Flush()
    $ms.Write($imgBytes, 0, $imgBytes.Length)
    $sw.Write("`r`n--$boundary--`r`n"); $sw.Flush()
    $body = $ms.ToArray(); $ms.Dispose()
    $hdrs = @{ Cookie = $sc; "Content-Type" = "multipart/form-data; boundary=$boundary" }
    try { Invoke-RestMethod "$Base/admin/floorplans/$fpId/image" -Method POST -Headers $hdrs -Body $body | Out-Null; Write-Host "  Floorplan image uploaded ($filename)" }
    catch { Write-Warning "  Image upload failed: $_" }
}

Write-Host "`nCreating floorplan..."
$fpID = 0
$seatIDs = @{}
$fpList = Invoke-RestMethod "$Base/api/floorplans" -Headers $jh -ErrorAction SilentlyContinue
if ($fpList) {
    foreach ($efp in $fpList) {
        if ($efp.name -eq "HQ Open Space") {
            $fpID = [int]$efp.id
            Write-Host "  Using existing floorplan 'HQ Open Space' id=$fpID"
            $existSeats = Invoke-RestMethod "$Base/api/seats?floorplan_id=$fpID" -Headers $jh -ErrorAction SilentlyContinue
            if ($existSeats) { foreach ($s in $existSeats) { $seatIDs[$s.label] = [int]$s.id } }
            break
        }
    }
}

if ($fpID -eq 0) {
    $fp = PostJSON "$Base/admin/floorplans" @{ name = "HQ Open Space"; site_id = $parisSiteId }
    if ($fp -and $fp.id) {
        $fpID = [int]$fp.id
        Write-Host "  Floorplan id=$fpID (created)"

        # Use provided demo image if available, otherwise generate a fallback PNG
        $localImg = Join-Path $PSScriptRoot "demo-floorplan.jpg"
        if (Test-Path $localImg) {
            Write-Host "  Using local image: $localImg"
            Send-FloorplanImage $fpID ([System.IO.File]::ReadAllBytes($localImg)) "demo-floorplan.jpg" "image/jpeg"
        }
        else {
            Write-Host "  No demo-floorplan.jpg found — generating placeholder image"
            Write-Host "  (Save the floor plan image as scripts\demo-floorplan.jpg for a realistic plan)"
            try { Send-FloorplanImage $fpID (New-FloorplanPNG) "floorplan.png" "image/png" }
            catch { Write-Warning "  Could not generate floor plan image: $_" }
        }

        # Seat positions calibrated for the 3D perspective office photo (demo-floorplan.jpg).
        $seats = @(
            @{ label = "A1"; x_pct = 7.0; y_pct = 76.0 },
            @{ label = "A2"; x_pct = 13.0; y_pct = 70.0 },
            @{ label = "A3"; x_pct = 7.0; y_pct = 66.0 },
            @{ label = "A4"; x_pct = 20.0; y_pct = 58.0 },
            @{ label = "A5"; x_pct = 16.0; y_pct = 51.0 },
            @{ label = "A6"; x_pct = 24.0; y_pct = 50.0 },
            @{ label = "A7"; x_pct = 26.0; y_pct = 37.0 },
            @{ label = "A8"; x_pct = 33.0; y_pct = 36.0 },
            @{ label = "B1"; x_pct = 58.0; y_pct = 41.0 },
            @{ label = "B2"; x_pct = 61.0; y_pct = 35.0 },
            @{ label = "B3"; x_pct = 64.0; y_pct = 45.0 },
            @{ label = "B4"; x_pct = 66.0; y_pct = 39.0 },
            @{ label = "B5"; x_pct = 65.0; y_pct = 28.0 }
        )
        foreach ($s in $seats) {
            $sr = PostJSON "$Base/admin/floorplans/$fpID/seats" $s
            if ($sr -and $sr.id) {
                $seatIDs[$s.label] = [int]$sr.id
                Write-Host "  Seat '$($s.label)' id=$($sr.id)"
            }
        }
    }
    else {
        Write-Warning "  Failed to create floorplan — skipping seats"
    }
}

# ── 4. Create teams ───────────────────────────────────────────────────────────
Write-Host "`nCreating teams..."
$teamDefs = @(
    @{ name = "Engineering"; country_codes = "FR, MA" },
    @{ name = "Marketing"; country_codes = "FR" },
    @{ name = "Sales"; country_codes = "FR, CZ" },
    @{ name = "HR"; country_codes = "FR" }
)
$teamIDs = @{}
foreach ($t in $teamDefs) {
    $r = PostJSON "$Base/admin/teams" @{ name = $t.name; country_codes = $t.country_codes }
    if ($r -and $r.id) {
        $teamIDs[$t.name] = [int]$r.id
        Write-Host "  '$($t.name)' [$($t.country_codes)] id=$($r.id)"
    }
    else {
        Write-Warning "  Failed to create team '$($t.name)' (may already exist)"
    }
}
# Resolve IDs for any teams that already existed
if ($teamIDs.Count -lt 4) {
    $existing = Invoke-RestMethod "$Base/api/teams" -Headers $jh -ErrorAction SilentlyContinue
    if ($existing) {
        foreach ($t in $existing) {
            if (-not $teamIDs[$t.name] -and (@("Engineering", "Marketing", "Sales", "HR") -contains $t.name)) {
                $teamIDs[$t.name] = [int]$t.id
                Write-Host "  '$($t.name)' id=$($t.id) (existing)"
            }
        }
    }
}

# Enable "Timesheets managed manually" + Jira integration + reminders for Sales and HR:
# their members declare daily activities (Jira ticket / ServiceNow / other)
# instead of monthly per-project day allocations.
$manualTeams = @(
    @{ name = "Sales"; jiraKey = "SCRM"; countries = "FR, CZ" },
    @{ name = "HR";    jiraKey = "HRXP"; countries = "FR" }
)
foreach ($mt in $manualTeams) {
    $tid = $teamIDs[$mt.name]
    if (-not $tid) { Write-Warning "  Team '$($mt.name)' not found, cannot enable manual timesheets"; continue }
    PutJSON "$Base/admin/teams/$tid" @{
        name                        = $mt.name
        country_codes               = $mt.countries
        jira_space_key              = $mt.jiraKey
        timesheets_managed_manually = $true
        remind_presence             = $true
        presence_reminder_days      = 5
        remind_activity             = $true
        activity_reminder_days      = 5
    }
    Write-Host "  '$($mt.name)' -> timesheets managed manually (Jira space: $($mt.jiraKey), reminders: 5d)"
}

# ── 4b. Assign users to sites ────────────────────────────────────────────────
Write-Host "`nAssigning user sites..."
$adminId = if ($U.admin) { $U.admin } else { 1 }
if ($adminId -and $parisSiteId) {
    PutJSON "$Base/api/admin/users/$adminId/site" @{ site_id = [int]$parisSiteId }
    Write-Host "  Administrator (id=$adminId) -> site 'Paris - WW HQ' (id=$parisSiteId)"
}

foreach ($userItem in $users) {
    $uid = $userIDs[$userItem.email]
    if (-not $uid) { continue }
    $sname = $userItem.site
    $sid = if ($sname -and $siteIDs[$sname]) { $siteIDs[$sname] } else { $parisSiteId }
    if ($sid) {
        PutJSON "$Base/api/admin/users/$uid/site" @{ site_id = [int]$sid }
        Write-Host "  $($userItem.name) (id=$uid) -> site '$sname' (id=$sid)"
    }
}

# ── 4c. Lockers & Floorplan locker ranges ───────────────────────────────────
Write-Host "`nCreating lockers & floorplan locker ranges..."
if ($parisSiteId -gt 0) {
    $existingParisLockers = Invoke-RestMethod "$Base/api/admin/lockers?site_id=$parisSiteId" -Headers $jh -ErrorAction SilentlyContinue
    if (-not $existingParisLockers -or $existingParisLockers.Count -eq 0) {
        $parisLockerDefs = @(
            @{ number = "L-01"; zone = "Zone A - North"; status = "active"; user_id = [int]$U.admin;  code = "1234"; notes = "Near entrance" },
            @{ number = "L-02"; zone = "Zone A - North"; status = "active"; user_id = [int]$U.alice;  code = "2468"; notes = "" },
            @{ number = "L-03"; zone = "Zone A - North"; status = "active"; user_id = [int]$U.bob;    code = "3579"; notes = "" },
            @{ number = "L-04"; zone = "Zone A - North"; status = "active"; user_id = [int]$U.claire; code = "4812"; notes = "" },
            @{ number = "L-05"; zone = "Zone A - North"; status = "active"; user_id = [int]$U.emma;   code = "5190"; notes = "" },
            @{ number = "L-06"; zone = "Zone A - North"; status = "active"; user_id = [int]$U.grace;  code = "6204"; notes = "" },
            @{ number = "L-07"; zone = "Zone B - South"; status = "active"; user_id = 0; code = ""; notes = "" },
            @{ number = "L-08"; zone = "Zone B - South"; status = "active"; user_id = 0; code = ""; notes = "" },
            @{ number = "L-09"; zone = "Zone B - South"; status = "active"; user_id = 0; code = ""; notes = "" },
            @{ number = "L-10"; zone = "Zone B - South"; status = "active"; user_id = 0; code = ""; notes = "" },
            @{ number = "L-11"; zone = "Zone B - South"; status = "active"; user_id = 0; code = ""; notes = "" },
            @{ number = "L-12"; zone = "Zone B - South"; status = "maintenance"; user_id = 0; code = ""; notes = "Lock mechanism under repair" }
        )
        $createdL = 0
        foreach ($lk in $parisLockerDefs) {
            $r = PostJSON "$Base/api/admin/lockers" @{
                site_id = [int]$parisSiteId
                number  = $lk.number
                zone    = $lk.zone
                status  = $lk.status
                user_id = $lk.user_id
                code    = $lk.code
                notes   = $lk.notes
            }
            if ($r -and $r.id) { $createdL++ }
        }
        Write-Host "  Paris - WW HQ: $createdL locker(s) created"
    }
    else {
        Write-Host "  Paris - WW HQ: $($existingParisLockers.Count) existing locker(s), skipping"
    }
}

$strasSiteId = if ($siteIDs["Strasbourg - Logistic site"]) { $siteIDs["Strasbourg - Logistic site"] } else { 0 }
if ($strasSiteId -gt 0) {
    $existingStrasLockers = Invoke-RestMethod "$Base/api/admin/lockers?site_id=$strasSiteId" -Headers $jh -ErrorAction SilentlyContinue
    if (-not $existingStrasLockers -or $existingStrasLockers.Count -eq 0) {
        $strasLockerDefs = @(
            @{ number = "S-01"; zone = "Zone Logistics"; status = "active"; user_id = [int]$U.david; code = "1122"; notes = "" },
            @{ number = "S-02"; zone = "Zone Logistics"; status = "active"; user_id = [int]$U.hugo;  code = "3344"; notes = "" },
            @{ number = "S-03"; zone = "Zone Logistics"; status = "active"; user_id = 0; code = ""; notes = "" },
            @{ number = "S-04"; zone = "Zone Logistics"; status = "active"; user_id = 0; code = ""; notes = "" },
            @{ number = "S-05"; zone = "Zone Logistics"; status = "active"; user_id = 0; code = ""; notes = "" },
            @{ number = "S-06"; zone = "Zone Logistics"; status = "active"; user_id = 0; code = ""; notes = "" }
        )
        $createdS = 0
        foreach ($lk in $strasLockerDefs) {
            $r = PostJSON "$Base/api/admin/lockers" @{
                site_id = [int]$strasSiteId
                number  = $lk.number
                zone    = $lk.zone
                status  = $lk.status
                user_id = $lk.user_id
                code    = $lk.code
                notes   = $lk.notes
            }
            if ($r -and $r.id) { $createdS++ }
        }
        Write-Host "  Strasbourg - Logistic site: $createdS locker(s) created"
    }
    else {
        Write-Host "  Strasbourg - Logistic site: $($existingStrasLockers.Count) existing locker(s), skipping"
    }
}

if ($fpID -gt 0) {
    $existingRanges = Invoke-RestMethod "$Base/api/admin/locker-ranges?floorplan_id=$fpID" -Headers $jh -ErrorAction SilentlyContinue
    if (-not $existingRanges -or $existingRanges.Count -eq 0) {
        $rangeDefs = @(
            @{ label = "Lockers L-01..L-06"; zone = "Zone A - North"; x_pct = 42.0; y_pct = 24.0 },
            @{ label = "Lockers L-07..L-12"; zone = "Zone B - South"; x_pct = 46.0; y_pct = 62.0 }
        )
        foreach ($rg in $rangeDefs) {
            $r = PostJSON "$Base/api/admin/floorplans/$fpID/locker-ranges" $rg
            if ($r -and $r.id) { Write-Host "  Locker range '$($rg.label)' id=$($r.id)" }
        }
    }
    else {
        Write-Host "  Floorplan id=$fpID already has $($existingRanges.Count) locker range(s)"
    }
}

# ── 5. Team members ───────────────────────────────────────────────────────────
Write-Host "`nAdding team members..."
$memberships = @(
    @{ team = "Engineering"; keys = @("admin", "alice", "bob", "claire", "david", "felix", "bertrand") },
    @{ team = "Marketing"; keys = @("emma", "grace", "hugo") },
    @{ team = "Sales"; keys = @("iris", "julien", "bob") },
    @{ team = "HR"; keys = @("admin", "alice", "emma") }
)
foreach ($m in $memberships) {
    $tid = $teamIDs[$m.team]
    if (-not $tid) { Write-Warning "  Team '$($m.team)' not found"; continue }
    foreach ($key in $m.keys) {
        $uid = $U[$key]
        if ($uid) { PostJSON "$Base/admin/teams/$tid/members" @{user_id = [int]$uid } | Out-Null }
    }
    Write-Host "  $($m.team) (id=$tid): $($m.keys -join ',')"
}

# ── 5a. Team Leaders ───────────────────────────────────────────────────────────
Write-Host "`nAssigning team leaders..."
$teamLeaderDefs = @(
    @{ team = "Engineering"; leaders = @("bob") },
    @{ team = "Marketing"; leaders = @("emma") },
    @{ team = "Sales"; leaders = @("bob") },
    @{ team = "HR"; leaders = @("emma") }
)
foreach ($tl in $teamLeaderDefs) {
    $tid = $teamIDs[$tl.team]
    if (-not $tid) { continue }
    $leaderUserIDs = @($tl.leaders | ForEach-Object { [int]$U[$_] } | Where-Object { $_ -gt 0 })
    PutJSON "$Base/api/admin/teams/$tid/leaders" @{ user_ids = $leaderUserIDs } | Out-Null
    Write-Host "  $($tl.team): $($tl.leaders -join ',') ($($leaderUserIDs -join ','))"
}

# ── 5b. Domains ────────────────────────────────────────────────────────────────
# Domains group several teams under one or more managers for aggregated
# activity reporting (see /admin/activity and /admin/projects-report?view=activities).
Write-Host "`nCreating domains..."
$domains = @(
    @{ name = "Go To Market"; managers = @("emma"); teams = @("Marketing", "Sales") },
    @{ name = "Corporate"; managers = @("alice"); teams = @("Engineering", "HR") }
)
foreach ($d in $domains) {
    # NB: use distinct names from $teamIDs (the team name->id map) — PowerShell
    # variable names are case-insensitive, so a local $teamIds would silently
    # overwrite it after the first iteration, breaking every domain after that.
    $domainManagerIds = @($d.managers | ForEach-Object { [int]$U[$_] })
    $domainTeamIds = @($d.teams    | ForEach-Object { [int]$teamIDs[$_] })
    $r = PostJSON "$Base/admin/domains" @{ name = $d.name; manager_ids = $domainManagerIds; team_ids = $domainTeamIds }
    if ($r -and $r.id) {
        Write-Host "  '$($d.name)' id=$($r.id) — managers: $($d.managers -join ','); teams: $($d.teams -join ',')"
    }
    else {
        Write-Warning "  Failed to create domain '$($d.name)' (may already exist)"
    }
}

# ── 6. Presences: M-3 (all users — on-site except Wed=remote) ─────────────────
Write-Host "`nSeeding $($m3.ToString('MMMM yyyy')) presences..."
$allUIDs = @($U.admin, $U.alice, $U.bob, $U.claire, $U.david, $U.emma, $U.felix, $U.grace, $U.hugo, $U.iris, $U.julien, $U.bertrand)
$userCountry = @{
    $U.felix = "MA"
    $U.iris  = "MA"
}
function Get-UserCountry ([int]$uid) {
    if ($userCountry.ContainsKey($uid)) { return $userCountry[$uid] }
    return "FR"
}

function SetPresenceHalf ([int]$uid, [string[]]$dates, [int]$statusId, [string]$half) {
    if (-not $dates -or $dates.Count -eq 0) { return }
    PostJSON "$Base/api/presences" @{ user_id = $uid; dates = @($dates); status_id = $statusId; half = $half } | Out-Null
}

foreach ($uid in $allUIDs) {
    $cc = Get-UserCountry $uid
    $days3 = Get-WorkingDays $m3.Year $m3.Month $cc
    SetPresences $uid @($days3 | Where-Object { ([DateTime]::Parse($_)).DayOfWeek -ne 'Wednesday' }) $SITE
    SetPresences $uid @($days3 | Where-Object { ([DateTime]::Parse($_)).DayOfWeek -eq 'Wednesday' }) $REMOTE
}
Write-Host "  $($m3.ToString('MMM yyyy')) done for $($allUIDs.Count) users"

# ── 7. Presences: M-2 and M-1 (unique per-user patterns + half-days) ──────────
# Pattern: Wed always remote; an extra "remote day" per user for variety;
# 1-2 special-status days per user (LEAVE/SICK/TRIP/TRAINING).
Write-Host "`nSeeding $($m2.ToString('MMMM yyyy')) and $($m1.ToString('MMMM yyyy')) presences (per-user patterns)..."

# $remoteExtra: additional day-of-week that is remote (empty string = none)
# $specials: list of @{idx=N; st=statusId}  (negative idx = offset from end of working-day list)
# Returns non-billable dates (LEAVE / SICK / TRAINING) for that month.
function Initialize-DetailedMonth ([int]$year, [int]$month, [int]$uid, [string]$countryCode, [string]$remoteExtra, [array]$specials) {
    $days = Get-WorkingDays $year $month $countryCode
    $n = $days.Count
    $spec = @{}
    $nonBillable = @{}
    foreach ($s in $specials) {
        $i = if ($s.idx -lt 0) { $n + $s.idx } else { $s.idx }
        if ($i -ge 0 -and $i -lt $n) {
            $spec[$days[$i]] = $s.st
            if ($s.st -in @($LEAVE, $SICK, $TRAINING)) { $nonBillable[$days[$i]] = $true }
        }
    }
    $siteDays = @(); $remoteDays = @()
    foreach ($d in $days) {
        if ($spec.ContainsKey($d)) { continue }
        $dow = ([DateTime]::Parse($d)).DayOfWeek
        if ($dow -eq 'Wednesday' -or ($remoteExtra -and $dow -eq $remoteExtra)) { $remoteDays += $d }
        else { $siteDays += $d }
    }
    SetPresences $uid $siteDays   $SITE
    SetPresences $uid $remoteDays $REMOTE
    foreach ($kv in $spec.GetEnumerator()) { SetPresences $uid @($kv.Key) $kv.Value }
    return $nonBillable
}

$m1NonBillable = @{}
$detailedProfiles = @(
    @{ key = "admin";    uid = $U.admin;    extra = "";       m2 = @();                                                      m1 = @() },
    @{ key = "alice";    uid = $U.alice;    extra = "Friday"; m2 = @( @{idx = -1; st = $LEAVE } );                           m1 = @( @{idx = 4; st = $LEAVE } ) },
    @{ key = "bob";      uid = $U.bob;      extra = "Monday"; m2 = @();                                                      m1 = @( @{idx = 6; st = $TRIP } ) },
    @{ key = "claire";   uid = $U.claire;   extra = "Friday"; m2 = @();                                                      m1 = @( @{idx = -2; st = $TRIP } ) },
    @{ key = "david";    uid = $U.david;    extra = "Monday"; m2 = @();                                                      m1 = @( @{idx = 2; st = $LEAVE } ) },
    @{ key = "emma";     uid = $U.emma;     extra = "Friday"; m2 = @( @{idx = 3; st = $TRIP } );                             m1 = @( @{idx = -3; st = $TRIP }, @{idx = 5; st = $TRAINING } ) },
    @{ key = "felix";    uid = $U.felix;    extra = "Monday"; m2 = @( @{idx = 0; st = $SICK } );                             m1 = @( @{idx = 1; st = $SICK } ) },
    @{ key = "grace";    uid = $U.grace;    extra = "";       m2 = @();                                                      m1 = @( @{idx = -1; st = $LEAVE } ) },
    @{ key = "hugo";     uid = $U.hugo;     extra = "Friday"; m2 = @( @{idx = -2; st = $LEAVE } );                           m1 = @( @{idx = 7; st = $TRAINING } ) },
    @{ key = "iris";     uid = $U.iris;     extra = "Monday"; m2 = @();                                                      m1 = @() },
    @{ key = "julien";   uid = $U.julien;   extra = "Monday"; m2 = @( @{idx = 1; st = $SICK }, @{idx = 0; st = $TRAINING } ); m1 = @( @{idx = 3; st = $SICK } ) },
    @{ key = "bertrand"; uid = $U.bertrand; extra = "Friday"; m2 = @( @{idx = 5; st = $TRAINING } );                         m1 = @( @{idx = 8; st = $TRIP }, @{idx = -4; st = $LEAVE } ) }
)
foreach ($prof in $detailedProfiles) {
    $cc = Get-UserCountry $prof.uid
    $null = Initialize-DetailedMonth $m2.Year $m2.Month $prof.uid $cc $prof.extra $prof.m2
    $nb1  = Initialize-DetailedMonth $m1.Year $m1.Month $prof.uid $cc $prof.extra $prof.m1
    $m1NonBillable[$prof.uid] = $nb1
    Write-Host "  $($prof.key) [$cc]"
}

# Add a few half-day splits in M-1 so calendars show split cells
$m1WorkDays = Get-WorkingDays $m1.Year $m1.Month
if ($m1WorkDays.Count -ge 12) {
    # Admin: split On-site (AM) / Remote (PM) on last working day of M-1 (still 100% billable)
    $splitAdminDay = $m1WorkDays[-1]
    SetPresenceHalf $U.admin @($splitAdminDay) $SITE "AM"
    SetPresenceHalf $U.admin @($splitAdminDay) $REMOTE "PM"
    # Claire: On-site (AM) / Leave (PM)
    $splitClaireDay = $m1WorkDays[9]
    SetPresenceHalf $U.claire @($splitClaireDay) $SITE "AM"
    SetPresenceHalf $U.claire @($splitClaireDay) $LEAVE "PM"
    # David: Remote (AM) / Training (PM)
    $splitDavidDay = $m1WorkDays[10]
    SetPresenceHalf $U.david @($splitDavidDay) $REMOTE "AM"
    SetPresenceHalf $U.david @($splitDavidDay) $TRAINING "PM"
    Write-Host "  Half-day splits added (admin=$splitAdminDay, claire=$splitClaireDay, david=$splitDavidDay)"
}

# Current month (M0) baseline presences + guarantee Paris HQ staff are On-site on $fpDate for floorplan screenshot
Write-Host "`nSeeding $($Now.ToString('MMMM yyyy')) baseline presences..."
foreach ($uid in $allUIDs) {
    $cc = Get-UserCountry $uid
    $daysCur = Get-WorkingDays $Now.Year $Now.Month $cc
    SetPresences $uid @($daysCur | Where-Object { ([DateTime]::Parse($_)).DayOfWeek -ne 'Wednesday' }) $SITE
    SetPresences $uid @($daysCur | Where-Object { ([DateTime]::Parse($_)).DayOfWeek -eq 'Wednesday' }) $REMOTE
}
$fpCursor = $Now.Date
while ($fpCursor.DayOfWeek -in 'Saturday', 'Sunday' -or $nonImputedSet[$fpCursor.ToString("yyyy-MM-dd")]) {
    $fpCursor = $fpCursor.AddDays(-1)
}
$fpDate = $fpCursor.ToString("yyyy-MM-dd")
foreach ($uid in @($U.admin, $U.alice, $U.bob, $U.claire, $U.emma, $U.grace, $U.bertrand)) {
    SetPresences $uid @($fpDate) $SITE
}
Write-Host "  $($Now.ToString('MMM yyyy')) done; floorplan showcase date = $fpDate"

# ── 8. Seat reservations (M-2, M-1, and showcase floorplan date + guest) ─────
$seatA1 = if ($seatIDs -and $seatIDs["A1"]) { $seatIDs["A1"] } else { 1 }
$seatA2 = if ($seatIDs -and $seatIDs["A2"]) { $seatIDs["A2"] } else { 2 }
$seatA4 = if ($seatIDs -and $seatIDs["A4"]) { $seatIDs["A4"] } else { 4 }
$seatA5 = if ($seatIDs -and $seatIDs["A5"]) { $seatIDs["A5"] } else { 5 }
$seatB1 = if ($seatIDs -and $seatIDs["B1"]) { $seatIDs["B1"] } else { 9 }
$seatB3 = if ($seatIDs -and $seatIDs["B3"]) { $seatIDs["B3"] } else { 11 }
Write-Host "`nBooking seat reservations (seat A1 id=$seatA1, floorplan date=$fpDate)..."
$adminSiteDaysM2 = @(Get-WorkingDays $m2.Year $m2.Month | Where-Object {
        ([DateTime]::Parse($_)).DayOfWeek -notin 'Wednesday'
    } | Select-Object -First 10)
$r = PostJSON "$Base/api/reservations/bulk" @{ seat_id = $seatA1; dates = $adminSiteDaysM2; half = "full" }
if ($r) { Write-Host "  Seat A1 reserved (M-2): $($r.booked) days" }

$adminSiteDaysM1 = @(Get-WorkingDays $m1.Year $m1.Month | Where-Object {
        ([DateTime]::Parse($_)).DayOfWeek -notin 'Wednesday'
    } | Select-Object -First 8)
$r1 = PostJSON "$Base/api/reservations/bulk" @{ seat_id = $seatA1; dates = $adminSiteDaysM1; half = "full" }
if ($r1) { Write-Host "  Seat A1 reserved (M-1): $($r1.booked) days" }

# Showcase live floorplan date ($fpDate) with own seat, taken seats, and guest seat
$fpRes = PostJSON "$Base/api/reservations" @{ seat_id = $seatA1; date = $fpDate; half = "full" }
if ($fpRes) { Write-Host "  admin -> seat A1 ($fpDate)" }
$fpBookings = @(
    @{ user = "alice";  seat = $seatA2; label = "A2"; guest = "" },
    @{ user = "alice";  seat = $seatA5; label = "A5"; guest = "Marc Lefèvre (Visitor)" },
    @{ user = "bob";    seat = $seatA4; label = "A4"; guest = "" },
    @{ user = "claire"; seat = $seatB1; label = "B1"; guest = "" },
    @{ user = "grace";  seat = $seatB3; label = "B3"; guest = "" }
)
foreach ($fb in $fpBookings) {
    $uCreds = $userCreds[$fb.user]
    if (-not $uCreds) { continue }
    $uh = LoginAs $uCreds
    $payload = @{ seat_id = [int]$fb.seat; date = $fpDate; half = "full"; guest_name = $fb.guest }
    $body = $payload | ConvertTo-Json -Compress
    try {
        Invoke-RestMethod "$Base/api/reservations" -Method POST -Headers $uh -Body $body | Out-Null
        $guestNote = if ($fb.guest) { " [guest: $($fb.guest)]" } else { "" }
        Write-Host "  $($fb.user) -> seat $($fb.label) ($fpDate)$guestNote"
    }
    catch {
        $m = $_.ErrorDetails.Message; if (-not $m) { $m = $_.Exception.Message }
        Write-Warning "  floorplan booking $($fb.user) seat $($fb.label) -> $m"
    }
}

# ── 9. Projects ───────────────────────────────────────────────────────────────
Write-Host "`nCreating projects..."
# Give alice projects_manager role (in addition to her team_manager role)
$aliceId = if ($U.alice) { $U.alice } elseif ($userIDs["alice.martin@corp.local"]) { $userIDs["alice.martin@corp.local"] } else { 2 }
PutJSON "$Base/api/users/$aliceId/roles" @{ roles = @("team_manager", "projects_manager") } | Out-Null
Write-Host "  alice: roles set to team_manager + projects_manager"

$projIDs = @{}
# Pre-load any projects that already exist so we never create duplicates
try {
    $existing = Invoke-RestMethod "$Base/api/admin/projects?active=" -Headers $jh -ErrorAction Stop
    if ($existing -and $existing.projects) {
        foreach ($p in $existing.projects) { $projIDs[$p.code] = [int]$p.id }
        Write-Host "  $($projIDs.Count) existing project(s) resolved"
    }
}
catch { Write-Warning "  Could not pre-load existing projects" }

# Project dates are relative to the current year / month
$yearStart  = Get-FirstDay $CurYear 1
$yearEnd    = Get-LastDay  $CurYear 12
$m1End      = Get-LastDay  $m1.Year $m1.Month
$m2Start    = Get-FirstDay $m2.Year $m2.Month
$campStart  = Get-FirstDay $m3.Year $m3.Month
$betaEnd    = Get-LastDay  $Now.AddMonths(3).Year $Now.AddMonths(3).Month
$migrEnd    = Get-LastDay  $Now.AddMonths(2).Year $Now.AddMonths(2).Month
$uxqaEnd    = Get-LastDay  $Now.AddMonths(1).Year $Now.AddMonths(1).Month
$hrxpStart  = Get-FirstDay $Now.AddMonths(-5).Year $Now.AddMonths(-5).Month

$projectDefs = @(
    # On track
    @{ name = "Alpha Platform";       code = "ALPHA"; team = "Engineering"; active = $true; mini_project = $false; start_date = $yearStart; initial_end_date = $yearEnd; end_date = $yearEnd },
    # Delayed (end_date pushed past initial_end_date)
    @{ name = "Beta App";             code = "BETA";  team = "Engineering"; active = $true; mini_project = $false; start_date = $yearStart; initial_end_date = $m1End;   end_date = $betaEnd },
    # Overdue (active project whose end_date has passed)
    @{ name = "Campaign Spring";      code = "CAMP";  team = "Marketing";   active = $true; mini_project = $false; start_date = $campStart; initial_end_date = $m1End;   end_date = $m1End },
    # Mini-projects
    @{ name = "Cloud SSO Migration";  code = "MIGR";  team = "Engineering"; active = $true; mini_project = $true;  start_date = $m2Start;   initial_end_date = $migrEnd; end_date = $migrEnd },
    @{ name = "UX Accessibility Audit"; code = "UXQA"; team = "Marketing";  active = $true; mini_project = $true;  start_date = $m2Start;   initial_end_date = $uxqaEnd; end_date = $uxqaEnd },
    # Manual-timesheet teams' projects (also tracked for classic comparison)
    @{ name = "Sales CRM";            code = "SCRM";  team = "Sales";       active = $true; mini_project = $false; start_date = $yearStart; initial_end_date = $yearEnd; end_date = $yearEnd },
    @{ name = "HR Transformation";    code = "HRXP";  team = "HR";          active = $true; mini_project = $false; start_date = $hrxpStart; initial_end_date = $yearEnd; end_date = $yearEnd }
)
foreach ($p in $projectDefs) {
    $tid = $teamIDs[$p.team]
    $payload = @{
        name             = $p.name
        code             = $p.code
        team_id          = [int]$tid
        active           = $p.active
        mini_project     = $p.mini_project
        start_date       = $p.start_date
        initial_end_date = $p.initial_end_date
        end_date         = $p.end_date
    }
    if ($projIDs[$p.code]) {
        $eid = $projIDs[$p.code]
        PutJSON "$Base/api/admin/projects/$eid" $payload | Out-Null
        Write-Host "  '$($p.code)' '$($p.name)' id=$eid (updated)"
        continue
    }
    $r = PostJSON "$Base/api/admin/projects" $payload
    if ($r -and $r.id) {
        $projIDs[$p.code] = [int]$r.id
        Write-Host "  '$($p.code)' '$($p.name)' id=$($r.id)"
    }
    else {
        Write-Warning "  Failed to create project '$($p.code)'"
    }
}
# Resolve IDs for any projects that still failed
if ($projIDs.Count -lt $projectDefs.Count) {
    try {
        $existing = Invoke-RestMethod "$Base/api/admin/projects?active=" -Headers $jh
        if ($existing -and $existing.projects) {
            foreach ($p in $existing.projects) {
                if (-not $projIDs[$p.code] -and (@("ALPHA", "BETA", "CAMP", "MIGR", "UXQA", "SCRM", "HRXP") -contains $p.code)) {
                    $projIDs[$p.code] = [int]$p.id
                    Write-Host "  '$($p.code)' id=$($p.id) (resolved)"
                }
            }
        }
    }
    catch { Write-Warning "  Could not resolve remaining project IDs" }
}

# ── 10. Project members ───────────────────────────────────────────────────────
Write-Host "`nAssigning project members..."
function SetMembers ($projCode, [int[]]$userKeys) {
    $projId = $projIDs[$projCode]
    if (-not $projId) { Write-Warning "  Project '$projCode' not found"; return }
    $uids = @($userKeys | ForEach-Object { [int]$_ } | Where-Object { $_ -gt 0 } | Select-Object -Unique)
    $body = @{ user_ids = $uids } | ConvertTo-Json -Compress
    try {
        Invoke-RestMethod "$Base/api/admin/projects/$projId/members" -Method PUT -Headers $jh -Body $body | Out-Null
        Write-Host "  $projCode (id=$projId): $($uids.Count) member(s)"
    }
    catch { Write-Warning "  SetMembers $projCode -> $($_.Exception.Message)" }
}

SetMembers "ALPHA" @($U.admin, $U.alice, $U.bob, $U.claire, $U.david, $U.felix, $U.bertrand)
SetMembers "BETA"  @($U.admin, $U.alice, $U.bob, $U.claire, $U.david, $U.felix, $U.bertrand)
SetMembers "CAMP"  @($U.emma, $U.grace, $U.hugo)
SetMembers "MIGR"  @($U.admin, $U.alice, $U.bob, $U.bertrand)
SetMembers "UXQA"  @($U.emma, $U.grace, $U.hugo)
SetMembers "SCRM"  @($U.bob, $U.iris, $U.julien)
SetMembers "HRXP"  @($U.admin, $U.alice, $U.emma)

# ── 11. Project time declarations ─────────────────────────────────────────────
Write-Host "`nDeclaring project time for users..."

function DeclareTime ($headers, $projectId, $year, $month, $days) {
    $body = @{ project_id = [int]$projectId; year = [int]$year; month = [int]$month; days = [double]$days } | ConvertTo-Json -Compress
    try { Invoke-RestMethod "$Base/api/project-time" -Method POST -Headers $headers -Body $body | Out-Null; return $true }
    catch { $m = $_.ErrorDetails.Message; if (-not $m) { $m = $_.Exception.Message }; Write-Warning "    project-time $projectId -> $m"; return $false }
}
function GetBillable ($headers, $year, $month) {
    try { $r = Invoke-RestMethod "$Base/api/projects?year=$year&month=$month" -Headers $headers; return [double]$r.billable_days }
    catch { return 0.0 }
}
function RoundHalf ($v) { return [Math]::Round($v * 2) / 2 }

# Fraction of billable days to allocate per project per user.
# claire uses fillRemaining=$true on BETA so she reaches 100% and can certify M-1.
$projectAlloc = @{
    "admin"    = @( @{c = "ALPHA"; f = 0.50 }, @{c = "BETA"; f = 0.25 }, @{c = "MIGR"; f = 0.15; minYM = $m2Start.Substring(0,7) }, @{c = "HRXP"; f = 0.05 } )
    "alice"    = @( @{c = "ALPHA"; f = 0.50 }, @{c = "BETA"; f = 0.25 }, @{c = "MIGR"; f = 0.15; minYM = $m2Start.Substring(0,7) }, @{c = "HRXP"; f = 0.05 } )
    "bob"      = @( @{c = "ALPHA"; f = 0.40 }, @{c = "BETA"; f = 0.30 }, @{c = "MIGR"; f = 0.15; minYM = $m2Start.Substring(0,7) }, @{c = "SCRM"; f = 0.05 } )
    "claire"   = @( @{c = "ALPHA"; f = 0.70 }, @{c = "BETA"; f = 0.30; fill = $true } )
    "david"    = @( @{c = "ALPHA"; f = 0.50 }, @{c = "BETA"; f = 0.40 } )
    "emma"     = @( @{c = "CAMP";  f = 0.65 }, @{c = "UXQA"; f = 0.15; minYM = $m2Start.Substring(0,7) }, @{c = "HRXP"; f = 0.10 } )
    "felix"    = @( @{c = "BETA";  f = 0.80 } )
    "grace"    = @( @{c = "CAMP";  f = 0.70 }, @{c = "UXQA"; f = 0.20; minYM = $m2Start.Substring(0,7) } )
    "hugo"     = @( @{c = "CAMP";  f = 0.65 }, @{c = "UXQA"; f = 0.15; minYM = $m2Start.Substring(0,7) } )
    "iris"     = @( @{c = "SCRM";  f = 0.80 } )
    "julien"   = @( @{c = "SCRM";  f = 0.85 } )
    "bertrand" = @( @{c = "ALPHA"; f = 0.45 }, @{c = "BETA"; f = 0.25 }, @{c = "MIGR"; f = 0.20; minYM = $m2Start.Substring(0,7) } )
}
# Seed the three most recently completed months
$seedMonths = @(
    @{ year = $m3.Year; month = $m3.Month },
    @{ year = $m2.Year; month = $m2.Month },
    @{ year = $m1.Year; month = $m1.Month }
)

foreach ($key in $projectAlloc.Keys) {
    $creds = $userCreds[$key]
    $headers = LoginAs $creds
    $userAllocList = $projectAlloc[$key]
    Write-Host "  $key"
    foreach ($ym in $seedMonths) {
        $ymKey = "$($ym.year)-$('{0:D2}' -f $ym.month)"
        $billable = GetBillable $headers $ym.year $ym.month
        if ($billable -le 0) { continue }
        $remaining = $billable
        foreach ($a in $userAllocList) {
            if ($a.minYM -and $ymKey -lt $a.minYM) { continue }
            $projID = $projIDs[$a.c]
            if (-not $projID) { continue }
            $days = if ($a.fill) { RoundHalf $remaining } else { RoundHalf ($billable * $a.f) }
            if ($days -gt $remaining) { $days = RoundHalf $remaining }
            if ($days -le 0) { continue }
            if (DeclareTime $headers $projID $ym.year $ym.month $days) {
                $remaining -= $days
                Write-Host "    $ymKey $($a.c): $days d (billable=$billable)"
            }
        }
    }
}

# ── 12. Team activities (Timesheets managed manually) ────────────────────────
# Members of the Sales and HR teams (manual mode, enabled above) declare daily
# activities instead of monthly project days: Jira tickets (with Domain/CC),
# ServiceNow requests, or other/administrative work.
Write-Host "`nDeclaring team activities (Sales & HR — manual timesheets)..."
function DeclareActivity ($headers, $date, $type, $jiraKey, $jiraTitle, $jiraDomainCC, $jiraIssueType, $jiraEpicKey, $jiraEpicTitle, $comment, $percentage) {
    $body = @{
        date            = $date
        activity_type   = $type
        jira_key        = $jiraKey
        jira_title      = $jiraTitle
        jira_domain_cc  = $jiraDomainCC
        jira_issue_type = $jiraIssueType
        jira_epic_key   = $jiraEpicKey
        jira_epic_title = $jiraEpicTitle
        comment         = $comment
        percentage      = [double]$percentage
    } | ConvertTo-Json -Compress
    try { Invoke-RestMethod "$Base/api/project-activities" -Method POST -Headers $headers -Body $body | Out-Null; return $true }
    catch { $m = $_.ErrorDetails.Message; if (-not $m) { $m = $_.Exception.Message }; Write-Warning "    activity $date -> $m"; return $false }
}

$jiraCatalog = @{
    "SCRM" = @(
        @{ key = "SCRM-101"; title = "Salesforce Quote-to-Cash API sync";  dcc = "CRM - SALES OPS";    it = "Story";       ek = "SCRM-100"; et = "CRM Global Transformation" },
        @{ key = "SCRM-102"; title = "B2B Portal checkout latency fix";    dcc = "DIGITAL - COMMERCE"; it = "Bug";         ek = "SCRM-100"; et = "CRM Global Transformation" },
        @{ key = "SCRM-103"; title = "Regional pricing rules engine";      dcc = "CRM - SALES OPS";    it = "Improvement"; ek = "SCRM-100"; et = "CRM Global Transformation" },
        @{ key = "SCRM-104"; title = "Partner onboarding webhook retry";   dcc = "INT - PLATFORM";     it = "Task";        ek = "";         et = "" }
    )
    "HRXP" = @(
        @{ key = "HRXP-201"; title = "Workday payroll export connector";   dcc = "CORP - HRIS";      it = "Improvement"; ek = "HRXP-203"; et = "Annual review SSO integration" },
        @{ key = "HRXP-202"; title = "Onboarding checklist automation";    dcc = "CORP - HRIS";      it = "Story";       ek = "HRXP-203"; et = "Annual review SSO integration" },
        @{ key = "HRXP-203"; title = "Annual review SSO integration";      dcc = "INT - PLATFORM";   it = "Epic";        ek = "HRXP-203"; et = "Annual review SSO integration" },
        @{ key = "HRXP-204"; title = "GDPR retention purge job";           dcc = "SEC - COMPLIANCE"; it = "Task";        ek = "";         et = "" }
    )
}
$snComments = @(
    "INC0021401 - User access & role provisioning",
    "REQ0045112 - Production data extract request",
    "INC0021489 - Webhook timeout incident triage",
    "REQ0045198 - Security audit evidence support"
)
$otherComments = @(
    "Sprint planning & backlog refinement",
    "Quarterly team workshop & roadmap sync",
    "Documentation & knowledge transfer"
)

$manualUsers = @(
    @{ key = "bob";    uid = $U.bob;    team = "SCRM"; offset = 0 },
    @{ key = "iris";   uid = $U.iris;   team = "SCRM"; offset = 1 },
    @{ key = "julien"; uid = $U.julien; team = "SCRM"; offset = 2 },
    @{ key = "admin";  uid = $U.admin;  team = "HRXP"; offset = 2 },
    @{ key = "alice";  uid = $U.alice;  team = "HRXP"; offset = 1 },
    @{ key = "emma";   uid = $U.emma;   team = "HRXP"; offset = 0 }
)
foreach ($mu in $manualUsers) {
    $creds = $userCreds[$mu.key]
    $headers = LoginAs $creds
    # Skip if already seeded for M-1
    try {
        $existingActs = Invoke-RestMethod "$Base/api/project-activities?year=$($m1.Year)&month=$($m1.Month)" -Headers $headers -ErrorAction SilentlyContinue
        if ($existingActs -and $existingActs.activities -and $existingActs.activities.Count -gt 0) {
            Write-Host "  $($mu.key): $($existingActs.activities.Count) existing activities in $($m1.ToString('MMM yyyy')), skipping"
            continue
        }
    }
    catch {}

    $tickets = $jiraCatalog[$mu.team]
    $nbSet = $m1NonBillable[$mu.uid]
    $cc = Get-UserCountry $mu.uid
    $days = Get-WorkingDays $m1.Year $m1.Month $cc
    $declared = 0
    for ($i = 0; $i -lt $days.Count; $i++) {
        $d = $days[$i]
        if ($nbSet -and $nbSet[$d]) { continue }
        $slot = ($i + $mu.offset) % 5
        $t1 = $tickets[($i + $mu.offset) % $tickets.Count]
        $t2 = $tickets[($i + $mu.offset + 1) % $tickets.Count]
        $sn = $snComments[($i + $mu.offset) % $snComments.Count]
        $ot = $otherComments[($i + $mu.offset) % $otherComments.Count]

        switch ($slot) {
            0 {
                if (DeclareActivity $headers $d "jira" $t1.key $t1.title $t1.dcc $t1.it $t1.ek $t1.et "" 100) { $declared++ }
            }
            1 {
                if (DeclareActivity $headers $d "jira" $t1.key $t1.title $t1.dcc $t1.it $t1.ek $t1.et "" 60) { $declared++ }
                if (DeclareActivity $headers $d "servicenow" "" "" "" "" "" "" $sn 40) { $declared++ }
            }
            2 {
                if (DeclareActivity $headers $d "jira" $t1.key $t1.title $t1.dcc $t1.it $t1.ek $t1.et "" 50) { $declared++ }
                if (DeclareActivity $headers $d "jira" $t2.key $t2.title $t2.dcc $t2.it $t2.ek $t2.et "" 50) { $declared++ }
            }
            3 {
                if (DeclareActivity $headers $d "servicenow" "" "" "" "" "" "" $sn 100) { $declared++ }
            }
            4 {
                if (DeclareActivity $headers $d "other" "" "" "" "" "" "" $ot 100) { $declared++ }
            }
        }
    }
    Write-Host "  $($mu.key): $declared activity/activities declared for $($m1.ToString('MMM yyyy'))"
}

# ── 12b. Monthly certifications (M-1) ─────────────────────────────────────────
# Certify presence declarations for several users (leaving admin uncertified so
# the calendar showcase displays the Certify button) and certify 100% project
# declarations for claire (classic) and iris (manual) so Activity Report shows both seals.
Write-Host "`nCertifying M-1 declarations..."
foreach ($k in @("alice", "claire", "emma", "iris")) {
    $uh = LoginAs $userCreds[$k]
    $body = @{ year = [int]$m1.Year; month = [int]$m1.Month } | ConvertTo-Json -Compress
    try {
        Invoke-RestMethod "$Base/api/certify" -Method POST -Headers $uh -Body $body | Out-Null
        Write-Host "  $k : presence certified ($($m1.ToString('yyyy-MM')))"
    }
    catch {
        $m = $_.ErrorDetails.Message; if (-not $m) { $m = $_.Exception.Message }
        Write-Warning "  $k certify presence -> $m"
    }
}
foreach ($k in @("claire", "iris")) {
    $uh = LoginAs $userCreds[$k]
    $body = @{ year = [int]$m1.Year; month = [int]$m1.Month } | ConvertTo-Json -Compress
    try {
        Invoke-RestMethod "$Base/api/certify-project" -Method POST -Headers $uh -Body $body | Out-Null
        Write-Host "  $k : project certified ($($m1.ToString('yyyy-MM')))"
    }
    catch {
        $m = $_.ErrorDetails.Message; if (-not $m) { $m = $_.Exception.Message }
        Write-Warning "  $k certify project -> $m"
    }
}

Write-Host "`nSeed complete!"

# ── 13. News banners ──────────────────────────────────────────────────────────
Write-Host "`nCreating news banners..."
# Pre-load existing titles so we never create duplicates
$existingNewsTitles = @{}
try {
    $existingNews = Invoke-RestMethod "$Base/api/admin/news" -Headers $jh -ErrorAction Stop
    if ($existingNews) { foreach ($n in $existingNews) { $existingNewsTitles[$n.title] = $true } }
    Write-Host "  $($existingNewsTitles.Count) existing banner(s) found"
}
catch { Write-Warning "  Could not pre-load existing news banners" }

# Dates relative to today
$curMonthStart = Get-FirstDay $Now.Year $Now.Month
$curMonthEnd = Get-LastDay  $Now.Year $Now.Month
$maintenanceDay = $Now.AddDays(14).ToString("yyyy-MM-dd")
$recurStart = $Now.ToString("yyyy-MM") + "-20"
$recurEnd = $Now.ToString("yyyy-MM") + "-25"

$newsItems = @(
    @{
        title      = "🎉 Bienvenue sur myPresence !"
        content    = "This demo showcases all the features of myPresence. Check the [documentation](https://github.com/matoy/mypresence) to learn more."
        start_date = "$CurYear-01-01"
        end_date   = "$CurYear-12-31"
        bg_color   = "#16a34a"
        recurring  = $false
    },
    @{
        title      = "📅 Rappel : saisie des présences du mois"
        content    = "Pensez à renseigner vos présences pour le mois en cours avant le dernier jour. Contact : [RH](mailto:rh@corp.local)"
        start_date = $curMonthStart
        end_date   = $curMonthEnd
        bg_color   = "#2563eb"
        recurring  = $false
    },
    @{
        title      = "⚠️ Maintenance planifiée"
        content    = "Une maintenance du système est prévue prochainement. myPresence sera indisponible pendant une courte période."
        start_date = $maintenanceDay
        end_date   = $maintenanceDay
        bg_color   = "#dc2626"
        recurring  = $false
    },
    @{
        title      = "📋 Rappel mensuel : saisie des présences"
        content    = "Rappel : pensez à saisir vos présences avant le 25 de chaque mois. Questions ? Contactez [les RH](mailto:rh@corp.local)."
        start_date = $recurStart
        end_date   = $recurEnd
        bg_color   = "#7c3aed"
        recurring  = $true
    }
)
foreach ($n in $newsItems) {
    if ($existingNewsTitles[$n.title]) { Write-Host "  '$($n.title)' already exists, skipping"; continue }
    $r = PostJSON "$Base/api/admin/news" $n
    if ($r -and $r.id) { Write-Host "  '$($n.title)' id=$($r.id)" }
    else { Write-Warning "  Failed to create news '$($n.title)'" }
}

# ── 14. Acknowledge admin unread notifications (clean screenshot state) ──────
Write-Host "`nAcknowledging admin unread notifications..."
try {
    $unread = Invoke-RestMethod "$Base/api/notifications/unread" -Headers $jh -ErrorAction Stop
    $acked = 0
    if ($unread) {
        foreach ($un in $unread) {
            Invoke-RestMethod "$Base/api/notifications/$($un.id)/ack" -Method POST -Headers $jh | Out-Null
            $acked++
        }
    }
    Write-Host "  Acknowledged $acked notification(s)"
}
catch { Write-Warning "  Could not acknowledge notifications: $_" }

Write-Host "`nSeed complete (with news banners)!"
