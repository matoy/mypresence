// Presence App - JavaScript
// Calendar drag-to-select + Admin AJAX helpers

// ============================================================
// Dark Mode Toggle (Alpine.js component)
// ============================================================
function darkModeToggle() {
    return {
        mode: localStorage.getItem('darkMode') || 'system',
        get icon() {
            if (this.mode === 'light') return '☀️';
            if (this.mode === 'dark') return '🌙';
            return '🖥️';
        },
        get label() {
            if (this.mode === 'light') return (_t['nav.theme.light'] || 'Light');
            if (this.mode === 'dark') return (_t['nav.theme.dark'] || 'Dark');
            return (_t['nav.theme.system'] || 'System');
        },
        cycle() {
            const modes = ['system', 'light', 'dark'];
            const idx = modes.indexOf(this.mode);
            this.mode = modes[(idx + 1) % modes.length];
            localStorage.setItem('darkMode', this.mode);
            this.apply();
        },
        apply() {
            const prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
            if (this.mode === 'dark' || (this.mode === 'system' && prefersDark)) {
                document.documentElement.classList.add('dark');
            } else {
                document.documentElement.classList.remove('dark');
            }
        },
        init() {
            // Listen for system preference changes when in 'system' mode
            window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
                if (this.mode === 'system') this.apply();
            });
        }
    };
}

// ============================================================
// Calendar Component (Alpine.js)
// ============================================================
const _displayNameBracketRe = new RegExp('\\([^)]*\\)|\\[[^\\]]*\\]', 'g');

function formatDisplayNameJS(rawName) {
    const trimmed = (rawName || '').trim();
    if (!trimmed) return '';
    let cleaned = trimmed.replace(_displayNameBracketRe, ' ');
    const dashIdx = cleaned.indexOf(' - ');
    if (dashIdx >= 0) cleaned = cleaned.slice(0, dashIdx);
    const toLetters = (tok) => tok
        .normalize('NFD')
        .replace(/[\u0300-\u036f]/g, '')
        .replace(/[œŒ]/g, 'OE')
        .replace(/[æÆ]/g, 'AE')
        .replace(/ß/g, 'SS')
        .replace(/[øØ]/g, 'O')
        .replace(/[łŁ]/g, 'L')
        .replace(/[đĐ]/g, 'D')
        .replace(/[^\p{L}]/gu, '')
        .toUpperCase();
    const tokens = cleaned.trim().split(/\s+/).map(toLetters).filter(Boolean);
    if (tokens.length < 2) return trimmed;
    const first = Array.from(tokens[0])[0] || '';
    const last = Array.from(tokens[tokens.length - 1]).slice(0, 2).join('');
    return `${first}${last} - ${trimmed}`;
}

function calendarApp(statuses, currentUserId, isAdmin, presences, reservationDetails) {
    return {
        statuses: statuses || [],
        currentUserId: currentUserId,
        isAdmin: isAdmin,
        presences: presences || {},
        reservationDetails: reservationDetails || {},
        selecting: false,
        selectedUserId: null,
        selectedDates: [],
        startDate: null,
        showPicker: false,
        pickerX: 0,
        pickerY: 0,
        _selectButton: 0,          // mouse button that started the current selection
        _contextMenuViaMouseup: false, // flag to skip @contextmenu when mouseup already showed it
        // Half-day context menu state
        showContextMenu: false,
        contextMenuX: 0,
        contextMenuY: 0,
        contextMenuDate: null,
        contextMenuUserId: null,
        pendingHalf: 'full',
        longPressTimer: null,
        contextMenuForSelection: false,

        // Seat reservation modal state
        showSeatModal: false,
        seatFloorplans: [],
        seatFloorplanID: 0,
        seatFloorplanImage: '',
        seatModalSeats: [],
        seatModalLoading: false,
        selectedSeatID: null,
        seatBookingFor: 'self',
        seatGuestName: '',

        hasSelfReservation(date) {
            if (!date || !this.reservationDetails) return false;
            return !!this.reservationDetails[date]?.has_self;
        },

        hasGuestReservation(date) {
            if (!date || !this.reservationDetails) return false;
            const names = this.reservationDetails[date]?.guest_names;
            return !!(names && names.length > 0);
        },

        // Check if a cell is blocked (weekend or non-imputable holiday)
        isCellBlocked(userId, date) {
            const cell = document.querySelector(`[data-user-id="${userId}"][data-date="${date}"]`);
            if (!cell) return false;
            if (cell.dataset.weekend === "true") return true;
            if (cell.dataset.holiday === "true" && cell.dataset.holidayAllowImputed !== "true") return true;
            return false;
        },

        // Start selection on mousedown/touchstart
        startSelect(userId, date, event) {
            // Only allow editing own presences (admin/manager can edit anyone)
            if (!this.isAdmin && userId !== this.currentUserId) return;
            if (this.isCellBlocked(userId, date)) return;

            // Remember which button initiated the drag
            this._selectButton = event ? event.button : 0;
            const isTouch = event && event.type === 'touchstart';

            // Long-press (600ms) opens the context menu — touch only.
            // Mouse interactions use mouseup instead, so the timer must not fire.
            if (this.longPressTimer) clearTimeout(this.longPressTimer);
            this.longPressTimer = isTouch ? setTimeout(() => {
                this.longPressTimer = null;
                this.selecting = false;
                this.selectedDates = [];
                if (navigator.vibrate) navigator.vibrate(30);
                const cell = document.querySelector(`[data-user-id="${userId}"][data-date="${date}"]`);
                const rect = cell ? cell.getBoundingClientRect() : { left: 16, bottom: 120, width: 36 };
                this.openContextMenu(userId, date, {
                    clientX: Math.min(rect.left, window.innerWidth - 220),
                    clientY: Math.min(rect.bottom + 4, window.innerHeight - 230)
                });
            }, 600) : null;

            this.selecting = true;
            this.selectedUserId = userId;
            this.selectedDates = [date];
            this.startDate = date;
            this.showPicker = false;
        },

        // Extend selection on mousemove/touchmove
        extendSelect(userId, date) {
            if (!this.selecting || userId !== this.selectedUserId) return;
            if (this.isCellBlocked(userId, date)) return;

            // Cancel long-press as soon as the user drags to a new cell
            if (date !== this.startDate && this.longPressTimer) {
                clearTimeout(this.longPressTimer);
                this.longPressTimer = null;
            }

            // Build date range between startDate and current date
            const start = new Date(this.startDate);
            const end = new Date(date);
            const minDate = start < end ? start : end;
            const maxDate = start < end ? end : start;

            this.selectedDates = [];
            const current = new Date(minDate);
            while (current <= maxDate) {
                const d = current.toISOString().split('T')[0];
                if (!this.isCellBlocked(userId, d)) {
                    this.selectedDates.push(d);
                }
                current.setDate(current.getDate() + 1);
            }
        },

        // Handle touch move for mobile
        handleTouchMove(event) {
            // Cancel long-press if the finger moves
            if (this.longPressTimer) {
                clearTimeout(this.longPressTimer);
                this.longPressTimer = null;
            }
            if (!this.selecting) return;
            const touch = event.touches[0];
            const element = document.elementFromPoint(touch.clientX, touch.clientY);
            if (element) {
                const cell = element.closest('[data-user-id][data-date]');
                if (cell) {
                    const userId = parseInt(cell.dataset.userId);
                    const date = cell.dataset.date;
                    this.extendSelect(userId, date);
                }
            }
        },

        // Check if a cell is in the current selection
        isSelected(userId, date) {
            return this.selecting &&
                this.selectedUserId === userId &&
                this.selectedDates.includes(date);
        },

        // Apply a status to selected dates
        async applyStatus(statusId) {
            if (!this.selectedDates.length || !this.selectedUserId) return;

            try {
                const resp = await fetch('/api/presences', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({
                        user_id: this.selectedUserId,
                        dates: this.selectedDates,
                        status_id: statusId,
                        half: this.pendingHalf
                    })
                });
                if (resp.ok) {
                    window.location.reload();
                } else {
                    const data = await resp.json().catch(() => ({}));
                    if (resp.status === 423) {
                        alert((typeof _t !== 'undefined' && _t['cert.locked_warning']) || data.error || 'Déclaration certifiée : modification impossible pour ce mois.');
                    } else {
                        alert(data.error || (typeof _t !== 'undefined' && _t['fp.error']) || 'Erreur');
                    }
                }
            } catch (e) {
                alert((typeof _t !== 'undefined' && _t['fp.conn_error']) || 'Erreur de connexion');
            }
            this.pendingHalf = 'full';
            this.cancelSelect();
        },

        // Clear presences for selected dates
        async clearStatus() {
            if (!this.selectedDates.length || !this.selectedUserId) return;

            try {
                const resp = await fetch('/api/presences/clear', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({
                        user_id: this.selectedUserId,
                        dates: this.selectedDates,
                        half: ''
                    })
                });
                if (resp.ok) {
                    window.location.reload();
                } else {
                    const data = await resp.json().catch(() => ({}));
                    if (resp.status === 423) {
                        alert((typeof _t !== 'undefined' && _t['cert.locked_warning']) || data.error || 'Déclaration certifiée : modification impossible pour ce mois.');
                    } else {
                        alert(data.error || (typeof _t !== 'undefined' && _t['fp.error']) || 'Erreur');
                    }
                }
            } catch (e) {
                alert((typeof _t !== 'undefined' && _t['fp.conn_error']) || 'Erreur de connexion');
            }
            this.pendingHalf = 'full';
            this.cancelSelect();
        },

        cancelSelect() {
            this.selecting = false;
            this.selectedDates = [];
            this.selectedUserId = null;
            this.showPicker = false;
            this.showContextMenu = false;
            this.pendingHalf = 'full';
            this.contextMenuForSelection = false;
        },

        // Open right-click context menu for half-day selection
        openContextMenu(userId, date, event) {
            if (!this.isAdmin && userId !== this.currentUserId) return;
            if (this.isCellBlocked(userId, date)) return;
            // Ignore contextmenu events fired during an active selection (e.g. the
            // browser fires contextmenu on right-mousedown, before the button is
            // released). The mouseup handler will show the menu at the right time.
            if (this.selecting) return;
            // mouseup already set up the context menu for right-click release
            if (this._contextMenuViaMouseup) {
                this._contextMenuViaMouseup = false;
                return;
            }
            this.contextMenuForSelection = false;
            this.showContextMenu = true;
            this.showPicker = false;
            this.contextMenuDate = date;
            this.contextMenuUserId = userId;
            this.contextMenuX = Math.min(event.clientX + 5, window.innerWidth - 220);
            this.contextMenuY = Math.min(event.clientY + 5, window.innerHeight - 210);
        },

        // Select half (AM / full / PM) and open status picker
        selectHalf(half) {
            this.pendingHalf = half;
            this.showContextMenu = false;
            if (this.contextMenuForSelection && this.selectedDates.length > 0) {
                // Preserve multi-cell drag selection
                this.selectedUserId = this.contextMenuUserId;
            } else {
                this.selectedUserId = this.contextMenuUserId;
                this.selectedDates = [this.contextMenuDate];
            }
            this.contextMenuForSelection = false;
            this.pickerX = this.contextMenuX;
            this.pickerY = this.contextMenuY;
            this.showPicker = true;
        },

        // Check whether a date has at least one presence declared
        hasPresence(date) {
            if (!date) return false;
            const halves = this.presences[date];
            if (!halves) return false;
            return !!(halves['full'] || halves['AM'] || halves['PM']);
        },

        // Return the primary statusId for a date (full > AM > PM)
        getDateStatusId(date) {
            const halves = this.presences[date];
            if (!halves) return null;
            return halves['full'] || halves['AM'] || halves['PM'] || null;
        },

        // Generate and download an .ics file for the given date
        addToCalendar(date) {
            this.showContextMenu = false;
            const statusId = this.getDateStatusId(date);
            if (!statusId) return;
            const status = this.statuses.find(s => s.id === statusId);
            if (!status) return;

            let busyStatus, transp;
            if (status.billable && status.on_site) {
                busyStatus = 'FREE';
                transp = 'TRANSPARENT';
            } else if (status.billable && !status.on_site) {
                busyStatus = 'WORKINGELSEWHERE';
                transp = 'OPAQUE';
            } else {
                busyStatus = 'OOF';
                transp = 'OPAQUE';
            }

            const dtstart = date.replace(/-/g, '');
            const nextDay = new Date(date + 'T00:00:00');
            nextDay.setDate(nextDay.getDate() + 1);
            const dtend = nextDay.toISOString().split('T')[0].replace(/-/g, '');
            const uid = (typeof crypto !== 'undefined' && crypto.randomUUID)
                ? crypto.randomUUID()
                : (Date.now() + Math.random()).toString(36);

            const ics = [
                'BEGIN:VCALENDAR',
                'VERSION:2.0',
                'CALSCALE:GREGORIAN',
                'PRODID:-//Presence App//FR',
                'BEGIN:VEVENT',
                'UID:' + uid + '@presence-app',
                'DTSTART;VALUE=DATE:' + dtstart,
                'DTEND;VALUE=DATE:' + dtend,
                'SUMMARY:' + status.name,
                'TRANSP:' + transp,
                'X-MICROSOFT-CDO-BUSYSTATUS:' + busyStatus,
                'X-MICROSOFT-CDO-ALLDAYEVENT:TRUE',
                'X-MICROSOFT-CDO-REMINDER-SET:FALSE',
                'END:VEVENT',
                'END:VCALENDAR'
            ].join('\r\n');

            const blob = new Blob([ics], { type: 'text/calendar;charset=utf-8' });
            const url = URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = 'presence-' + date + '.ics';
            document.body.appendChild(a);
            a.click();
            document.body.removeChild(a);
            URL.revokeObjectURL(url);
        },

        // Returns the dates to use for bulk seat booking:
        // the active drag-selection if any, otherwise just the right-clicked date.
        getSeatBookingDates() {
            if (this.selectedDates.length > 0) {
                return this.selectedDates;
            }
            return this.contextMenuDate ? [this.contextMenuDate] : [];
        },

        // Open the seat picker modal, lazy-loading floorplans only.
        // Seats are loaded when the user picks a plan from the dropdown.
        async openSeatModal() {
            this.showContextMenu = false;
            this.showSeatModal = true;
            this.seatModalLoading = true;
            this.selectedSeatID = null;
            this.seatModalSeats = [];
            this.seatFloorplanID = 0;
            this.seatFloorplanImage = '';
            this.seatBookingFor = 'self';
            this.seatGuestName = '';
            try {
                const resp = await fetch('/api/floorplans');
                if (resp.ok) {
                    this.seatFloorplans = await resp.json();
                    // Auto-select the first plan and load its seats
                    if (this.seatFloorplans.length > 0) {
                        this.seatFloorplanID = this.seatFloorplans[0].id;
                        await this.loadSeatModalSeats();
                    }
                }
            } catch (e) {
                // ignore - modal will show empty state
            } finally {
                this.seatModalLoading = false;
            }
        },

        // Fetch seats for the currently selected floorplan in the modal.
        async loadSeatModalSeats() {
            if (!this.seatFloorplanID) return;
            this.seatModalLoading = true;
            this.selectedSeatID = null;
            this.seatFloorplanImage = '';
            try {
                const fp = this.seatFloorplans.find(f => f.id === this.seatFloorplanID);
                if (fp) this.seatFloorplanImage = fp.image_path || '';
                const dates = this.getSeatBookingDates();
                const params = new URLSearchParams({ half: this.pendingHalf || 'full' });
                if (dates.length > 0) params.set('dates', dates.join(','));
                const resp = await fetch(`/api/floorplans/${this.seatFloorplanID}/seats/status?${params}`);
                if (resp.ok) {
                    this.seatModalSeats = await resp.json();
                }
            } finally {
                this.seatModalLoading = false;
            }
        },

        // Submit bulk seat reservation for the active selection.
        async bookSeatsForSelection() {
            if (!this.selectedSeatID) return;
            const dates = this.getSeatBookingDates();
            if (!dates.length) return;
            const guestName = this.seatBookingFor === 'guest' ? this.seatGuestName.trim() : '';
            if (this.seatBookingFor === 'guest' && !guestName) return;
            this.showSeatModal = false;
            try {
                const resp = await fetch('/api/reservations/bulk', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({
                        seat_id: this.selectedSeatID,
                        dates: dates,
                        half: this.pendingHalf,
                        guest_name: guestName
                    })
                });
                if (!resp.ok) {
                    const d = await resp.json().catch(() => ({}));
                    alert(d.error || (typeof _t !== 'undefined' && _t['fp.error']) || 'Erreur lors de la réservation');
                }
            } catch (e) { /* ignore */ }
            window.location.reload();
        },

        // Cancel seat reservations for the active selection (type: 'self', 'guest', or 'all').
        async cancelSeatsForSelection(type = 'all') {
            this.showContextMenu = false;
            const dates = this.getSeatBookingDates();
            if (!dates.length) return;
            try {
                await fetch('/api/reservations/bulk', {
                    method: 'DELETE',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ dates, type })
                });
            } catch (e) { /* ignore */ }
            window.location.reload();
        },

        // Clear all halves for the context menu target date
        async clearDay() {
            this.showContextMenu = false;
            if (!this.contextMenuUserId || !this.contextMenuDate) return;
            try {
                const resp = await fetch('/api/presences/clear', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({
                        user_id: this.contextMenuUserId,
                        dates: [this.contextMenuDate],
                        half: ''
                    })
                });
                if (resp.ok) {
                    window.location.reload();
                } else {
                    const d = await resp.json().catch(() => ({}));
                    if (resp.status === 423) {
                        alert((typeof _t !== 'undefined' && _t['cert.locked_warning']) || d.error || 'Déclaration certifiée : modification impossible pour ce mois.');
                    } else {
                        alert(d.error || (typeof _t !== 'undefined' && _t['fp.error']) || 'Erreur');
                    }
                }
            } catch (e) {
                alert((typeof _t !== 'undefined' && _t['fp.conn_error']) || 'Erreur de connexion');
            }
        },

        // Initialize event listeners
        init() {
            // End selection on mouseup
            document.addEventListener('mouseup', (e) => {
                if (this.longPressTimer) {
                    clearTimeout(this.longPressTimer);
                    this.longPressTimer = null;
                }
                if (this.selecting && this.selectedDates.length > 0) {
                    this.selecting = false;

                    if (e.button === 2) {
                        // Right-click release: show AM/PM context menu for the selection
                        this._contextMenuViaMouseup = true;
                        this.contextMenuForSelection = this.selectedDates.length > 1;
                        this.contextMenuUserId = this.selectedUserId;
                        this.contextMenuDate = this.selectedDates[this.selectedDates.length - 1];
                        this.contextMenuX = Math.min(e.clientX + 5, window.innerWidth - 220);
                        this.contextMenuY = Math.min(e.clientY + 5, window.innerHeight - 210);
                        this.showContextMenu = true;
                        this.showPicker = false;
                    } else {
                        // Left-click release: show status picker directly
                        this.showPicker = true;
                        this.pickerX = Math.min(e.clientX + 10, window.innerWidth - 280);
                        this.pickerY = Math.min(e.clientY + 10, window.innerHeight - 400);
                    }
                }
            });

            // End selection on touchend
            document.addEventListener('touchend', (e) => {
                if (this.longPressTimer) {
                    clearTimeout(this.longPressTimer);
                    this.longPressTimer = null;
                }
                if (this.selecting && this.selectedDates.length > 0) {
                    const touch = e.changedTouches[0];
                    const x = Math.min(touch.clientX + 10, window.innerWidth - 220);
                    const y = Math.max(10, Math.min(touch.clientY - 10, window.innerHeight - 300));

                    if (this.selectedDates.length > 1) {
                        // Multi-cell drag: show context menu to choose AM/PM/full first
                        this.contextMenuForSelection = true;
                        this.contextMenuUserId = this.selectedUserId;
                        this.contextMenuDate = this.selectedDates[this.selectedDates.length - 1];
                        this.contextMenuX = x;
                        this.contextMenuY = y;
                        this.showContextMenu = true;
                        this.showPicker = false;
                    } else {
                        // Single cell: show picker directly
                        this.showPicker = true;
                        this.pickerX = Math.min(touch.clientX + 10, window.innerWidth - 280);
                        this.pickerY = Math.min(touch.clientY - 200, window.innerHeight - 400);
                        if (this.pickerY < 10) this.pickerY = 10;
                    }

                    this.selecting = false;
                }
            });

            // Close picker on Escape
            document.addEventListener('keydown', (e) => {
                if (e.key === 'Escape') {
                    this.cancelSelect();
                }
            });
        }
    };
}

// ============================================================
// Team Calendar Component (Alpine.js)
// Handles a multi-row presence table for team members.
// canEdit=true for team leaders / managers / global admins.
// allPresences: { userId: { date: { half: statusId } } }
// ============================================================
function teamCalendarApp(statuses, currentUserId, canEdit, allPresences, members) {
    return {
        statuses: statuses || [],
        currentUserId,
        canEdit,
        allPresences: allPresences || {},
        members: members || [],
        filterName: '',
        filterSite: '',

        get availableSites() {
            const set = new Set();
            (this.members || []).forEach(m => {
                if (m) {
                    const rawSid = (m.site_id !== undefined && m.site_id !== null) ? m.site_id : m.SiteID;
                    const sid = parseInt(rawSid, 10) || 0;
                    const sName = (m.site_name || m.SiteName || '').trim();
                    if (sid > 0 && sName !== '') {
                        set.add(sName);
                    }
                }
            });
            return Array.from(set).sort((a, b) => a.localeCompare(b));
        },

        get hasMembersWithoutSite() {
            return (this.members || []).some(m => {
                if (!m) return false;
                const rawSid = (m.site_id !== undefined && m.site_id !== null) ? m.site_id : m.SiteID;
                const sid = parseInt(rawSid, 10) || 0;
                const sName = (m.site_name || m.SiteName || '').trim();
                return sid <= 0 || sName === '';
            });
        },

        isMemberVisibleByID(memberId) {
            const m = (this.members || []).find(x => x && (x.id === memberId || x.ID === memberId));
            if (!m) return true;

            if (this.filterName) {
                const query = this.filterName.toLowerCase().trim();
                const rawName = (m.name || '').trim();
                const display = formatDisplayNameJS(rawName);
                if (!rawName.toLowerCase().includes(query) && !display.toLowerCase().includes(query)) {
                    return false;
                }
            }
            if (this.filterSite) {
                const rawSid = (m.site_id !== undefined && m.site_id !== null) ? m.site_id : m.SiteID;
                const sid = parseInt(rawSid, 10) || 0;
                const sName = (m.site_name || m.SiteName || '').trim();
                const hasNoSite = sid <= 0 || sName === '';

                if (this.filterSite === '__none__' || this.filterSite === 'unassigned') {
                    if (!hasNoSite) {
                        return false;
                    }
                } else if (hasNoSite || sName !== this.filterSite) {
                    return false;
                }
            }
            return true;
        },

        isMemberVisible(name, siteName) {
            if (this.filterName) {
                const query = this.filterName.toLowerCase().trim();
                if (!name || !name.toLowerCase().includes(query)) {
                    return false;
                }
            }
            if (this.filterSite) {
                const sName = (siteName || '').trim();
                const hasNoSite = sName === '';
                if (this.filterSite === '__none__' || this.filterSite === 'unassigned') {
                    if (!hasNoSite) {
                        return false;
                    }
                } else if (hasNoSite || sName !== this.filterSite) {
                    return false;
                }
            }
            return true;
        },

        get visibleMembersCount() {
            return (this.members || []).filter(m => m && this.isMemberVisibleByID(m.id || m.ID)).length;
        },

        get hasNoVisibleMembers() {
            if (this.members && this.members.length > 0) {
                return this.visibleMembersCount === 0;
            }
            return false;
        },

        selecting: false,
        selectedUserId: null,
        selectedDates: [],
        startDate: null,
        showPicker: false,
        pickerX: 0,
        pickerY: 0,
        _selectButton: 0,
        _contextMenuViaMouseup: false,
        showContextMenu: false,
        contextMenuX: 0,
        contextMenuY: 0,
        contextMenuDate: null,
        contextMenuUserId: null,
        pendingHalf: 'full',
        longPressTimer: null,
        contextMenuForSelection: false,

        // Seat reservation modal state
        showSeatModal: false,
        seatFloorplans: [],
        seatFloorplanID: 0,
        seatFloorplanImage: '',
        seatModalSeats: [],
        seatModalLoading: false,
        selectedSeatID: null,

        isCellBlocked(userId, date) {
            // Scope query to this Alpine root element to avoid cross-table conflicts.
            const root = this.$el || document;
            const cell = root.querySelector(`[data-user-id="${userId}"][data-date="${date}"]`);
            if (!cell) return false;
            if (cell.dataset.weekend === 'true') return true;
            if (cell.dataset.holiday === 'true' && cell.dataset.holidayAllowImputed !== 'true') return true;
            return false;
        },

        startSelect(userId, date, event) {
            if (!this.canEdit) return;
            if (this.isCellBlocked(userId, date)) return;

            this._selectButton = event ? event.button : 0;
            const isTouch = event && event.type === 'touchstart';

            if (this.longPressTimer) clearTimeout(this.longPressTimer);
            this.longPressTimer = isTouch ? setTimeout(() => {
                this.longPressTimer = null;
                this.selecting = false;
                this.selectedDates = [];
                if (navigator.vibrate) navigator.vibrate(30);
                const root = this.$el || document;
                const cell = root.querySelector(`[data-user-id="${userId}"][data-date="${date}"]`);
                const rect = cell ? cell.getBoundingClientRect() : { left: 16, bottom: 120 };
                this.openContextMenu(userId, date, {
                    clientX: Math.min(rect.left, window.innerWidth - 220),
                    clientY: Math.min(rect.bottom + 4, window.innerHeight - 230)
                });
            }, 600) : null;

            this.selecting = true;
            this.selectedUserId = userId;
            this.selectedDates = [date];
            this.startDate = date;
            this.showPicker = false;
        },

        extendSelect(userId, date) {
            if (!this.selecting || userId !== this.selectedUserId) return;
            if (this.isCellBlocked(userId, date)) return;
            if (date !== this.startDate && this.longPressTimer) {
                clearTimeout(this.longPressTimer);
                this.longPressTimer = null;
            }
            const start = new Date(this.startDate);
            const end = new Date(date);
            const minDate = start < end ? start : end;
            const maxDate = start < end ? end : start;
            this.selectedDates = [];
            const current = new Date(minDate);
            while (current <= maxDate) {
                const d = current.toISOString().split('T')[0];
                if (!this.isCellBlocked(userId, d)) this.selectedDates.push(d);
                current.setDate(current.getDate() + 1);
            }
        },

        handleTouchMove(event) {
            if (this.longPressTimer) { clearTimeout(this.longPressTimer); this.longPressTimer = null; }
            if (!this.selecting) return;
            const touch = event.touches[0];
            const element = document.elementFromPoint(touch.clientX, touch.clientY);
            if (element) {
                const cell = element.closest('[data-user-id][data-date]');
                if (cell) this.extendSelect(parseInt(cell.dataset.userId), cell.dataset.date);
            }
        },

        isSelected(userId, date) {
            return this.selecting && this.selectedUserId === userId && this.selectedDates.includes(date);
        },

        async applyStatus(statusId) {
            if (!this.selectedDates.length || !this.selectedUserId) return;
            try {
                const resp = await fetch('/api/presences', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ user_id: this.selectedUserId, dates: this.selectedDates, status_id: statusId, half: this.pendingHalf })
                });
                if (resp.ok) { window.location.reload(); }
                else {
                    const d = await resp.json().catch(() => ({}));
                    if (resp.status === 423) {
                        alert((typeof _t !== 'undefined' && _t['cert.locked_warning']) || d.error || 'Déclaration certifiée : modification impossible pour ce mois.');
                    } else {
                        alert(d.error || (typeof _t !== 'undefined' && _t['fp.error']) || 'Erreur');
                    }
                }
            } catch (e) { alert((typeof _t !== 'undefined' && _t['fp.conn_error']) || 'Erreur de connexion'); }
            this.pendingHalf = 'full';
            this.cancelSelect();
        },

        async clearStatus() {
            if (!this.selectedDates.length || !this.selectedUserId) return;
            try {
                const resp = await fetch('/api/presences/clear', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ user_id: this.selectedUserId, dates: this.selectedDates, half: '' })
                });
                if (resp.ok) { window.location.reload(); }
                else {
                    const d = await resp.json().catch(() => ({}));
                    if (resp.status === 423) {
                        alert((typeof _t !== 'undefined' && _t['cert.locked_warning']) || d.error || 'Déclaration certifiée : modification impossible pour ce mois.');
                    } else {
                        alert(d.error || (typeof _t !== 'undefined' && _t['fp.error']) || 'Erreur');
                    }
                }
            } catch (e) { alert((typeof _t !== 'undefined' && _t['fp.conn_error']) || 'Erreur de connexion'); }
            this.pendingHalf = 'full';
            this.cancelSelect();
        },

        // Returns dates for seat booking: active selection or just the right-clicked date.
        getSeatBookingDates() {
            if (this.selectedDates.length > 0) return this.selectedDates;
            return this.contextMenuDate ? [this.contextMenuDate] : [];
        },

        // Returns the target user ID for seat operations.
        getSeatBookingUserId() {
            return this.contextMenuUserId || this.selectedUserId;
        },

        async openSeatModal() {
            this.showContextMenu = false;
            this.showSeatModal = true;
            this.seatModalLoading = true;
            this.selectedSeatID = null;
            this.seatModalSeats = [];
            this.seatFloorplanID = 0;
            this.seatFloorplanImage = '';
            try {
                const resp = await fetch('/api/floorplans');
                if (resp.ok) {
                    this.seatFloorplans = await resp.json();
                    if (this.seatFloorplans.length > 0) {
                        this.seatFloorplanID = this.seatFloorplans[0].id;
                        await this.loadSeatModalSeats();
                    }
                }
            } catch (e) { /* ignore */ } finally {
                this.seatModalLoading = false;
            }
        },

        async loadSeatModalSeats() {
            if (!this.seatFloorplanID) return;
            this.seatModalLoading = true;
            this.selectedSeatID = null;
            this.seatFloorplanImage = '';
            try {
                const fp = this.seatFloorplans.find(f => f.id === this.seatFloorplanID);
                if (fp) this.seatFloorplanImage = fp.image_path || '';
                const dates = this.getSeatBookingDates();
                const params = new URLSearchParams({ half: this.pendingHalf || 'full' });
                if (dates.length > 0) params.set('dates', dates.join(','));
                const resp = await fetch(`/api/floorplans/${this.seatFloorplanID}/seats/status?${params}`);
                if (resp.ok) this.seatModalSeats = await resp.json();
            } finally {
                this.seatModalLoading = false;
            }
        },

        async bookSeatsForSelection() {
            if (!this.selectedSeatID) return;
            const dates = this.getSeatBookingDates();
            const userId = this.getSeatBookingUserId();
            if (!dates.length || !userId) return;
            this.showSeatModal = false;
            try {
                await fetch('/api/reservations/bulk', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ seat_id: this.selectedSeatID, dates, half: this.pendingHalf, user_id: userId })
                });
            } catch (e) { /* ignore */ }
            window.location.reload();
        },

        async cancelSeatsForSelection() {
            this.showContextMenu = false;
            const dates = this.getSeatBookingDates();
            const userId = this.getSeatBookingUserId();
            if (!dates.length || !userId) return;
            try {
                await fetch('/api/reservations/bulk', {
                    method: 'DELETE',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ dates, user_id: userId })
                });
            } catch (e) { /* ignore */ }
            window.location.reload();
        },

        async clearDay() {
            this.showContextMenu = false;
            if (!this.contextMenuUserId || !this.contextMenuDate) return;
            try {
                const resp = await fetch('/api/presences/clear', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ user_id: this.contextMenuUserId, dates: [this.contextMenuDate], half: '' })
                });
                if (resp.ok) { window.location.reload(); }
                else { const d = await resp.json(); alert(d.error || 'Erreur'); }
            } catch (e) { alert('Erreur de connexion'); }
        },

        cancelSelect() {
            this.selecting = false;
            this.selectedDates = [];
            this.selectedUserId = null;
            this.showPicker = false;
            this.showContextMenu = false;
            this.pendingHalf = 'full';
            this.contextMenuForSelection = false;
        },

        openContextMenu(userId, date, event) {
            if (!this.canEdit) return;
            if (this.isCellBlocked(userId, date)) return;
            if (this.selecting) return;
            if (this._contextMenuViaMouseup) { this._contextMenuViaMouseup = false; return; }
            this.contextMenuForSelection = false;
            this.showContextMenu = true;
            this.showPicker = false;
            this.contextMenuDate = date;
            this.contextMenuUserId = userId;
            this.contextMenuX = Math.min(event.clientX + 5, window.innerWidth - 220);
            this.contextMenuY = Math.min(event.clientY + 5, window.innerHeight - 210);
        },

        selectHalf(half) {
            this.pendingHalf = half;
            this.showContextMenu = false;
            this.selectedUserId = this.contextMenuUserId;
            if (!this.contextMenuForSelection || this.selectedDates.length === 0) {
                this.selectedDates = [this.contextMenuDate];
            }
            this.contextMenuForSelection = false;
            this.pickerX = this.contextMenuX;
            this.pickerY = this.contextMenuY;
            this.showPicker = true;
        },

        init() {
            document.addEventListener('mouseup', (e) => {
                if (this.longPressTimer) { clearTimeout(this.longPressTimer); this.longPressTimer = null; }
                if (this.selecting && this.selectedDates.length > 0) {
                    this.selecting = false;
                    if (e.button === 2) {
                        this._contextMenuViaMouseup = true;
                        this.contextMenuForSelection = this.selectedDates.length > 1;
                        this.contextMenuUserId = this.selectedUserId;
                        this.contextMenuDate = this.selectedDates[this.selectedDates.length - 1];
                        this.contextMenuX = Math.min(e.clientX + 5, window.innerWidth - 220);
                        this.contextMenuY = Math.min(e.clientY + 5, window.innerHeight - 210);
                        this.showContextMenu = true;
                        this.showPicker = false;
                    } else {
                        this.showPicker = true;
                        this.pickerX = Math.min(e.clientX + 10, window.innerWidth - 280);
                        this.pickerY = Math.min(e.clientY + 10, window.innerHeight - 400);
                    }
                }
            });
            document.addEventListener('touchend', (e) => {
                if (this.longPressTimer) { clearTimeout(this.longPressTimer); this.longPressTimer = null; }
                if (this.selecting && this.selectedDates.length > 0) {
                    const touch = e.changedTouches[0];
                    const x = Math.min(touch.clientX + 10, window.innerWidth - 220);
                    const y = Math.max(10, Math.min(touch.clientY - 10, window.innerHeight - 300));
                    if (this.selectedDates.length > 1) {
                        this.contextMenuForSelection = true;
                        this.contextMenuUserId = this.selectedUserId;
                        this.contextMenuDate = this.selectedDates[this.selectedDates.length - 1];
                        this.contextMenuX = x; this.contextMenuY = y;
                        this.showContextMenu = true; this.showPicker = false;
                    } else {
                        this.showPicker = true;
                        this.pickerX = Math.min(touch.clientX + 10, window.innerWidth - 280);
                        this.pickerY = Math.min(touch.clientY - 200, window.innerHeight - 400);
                        if (this.pickerY < 10) this.pickerY = 10;
                    }
                    this.selecting = false;
                }
            });
            document.addEventListener('keydown', (e) => {
                if (e.key === 'Escape') this.cancelSelect();
            });
        }
    };
}

// ============================================================
// Admin: Teams management
// ============================================================
// Admin: Teams management
// ============================================================
function teamsAdmin(initialTeams, countriesCatalog, allUsers, initialSites) {
    let teams = initialTeams;
    let countries = countriesCatalog;
    let users = allUsers;
    let sites = initialSites;
    if (!teams) {
        const el = document.getElementById('teams-json-data');
        if (el && el.textContent) {
            try { teams = JSON.parse(el.textContent); } catch (e) { teams = []; }
        }
    }
    if (!sites) {
        const el = document.getElementById('sites-json-data');
        if (el && el.textContent) {
            try { sites = JSON.parse(el.textContent); } catch (e) { sites = []; }
        }
    }
    if (!countries) {
        const el = document.getElementById('countries-json-data');
        if (el && el.textContent) {
            try { countries = JSON.parse(el.textContent); } catch (e) { countries = []; }
        }
    }
    if (!users) {
        const el = document.getElementById('users-json-data');
        if (el && el.textContent) {
            try { users = JSON.parse(el.textContent); } catch (e) { users = []; }
        }
    }
    const urlParams = new URLSearchParams(window.location.search);
    const rawMembers = urlParams.get('members') || 'all';
    const initialMembers = ['all', 'with', 'empty'].includes(rawMembers) ? rawMembers : 'all';

    return {
        teams: teams || [],
        sites: sites || [],
        countriesCatalog: countries || [],
        allUsers: users || [],
        newTeamName: '',
        newTeamJiraKey: '',
        newTeamManual: false,
        newTeamRequireComment: false,
        newTeamDomainId: 0,
        newTeamLeaderSearch: '',
        newTeamLeaderIds: [],
        newTeamRemindPresence: false,
        newTeamPresenceDays: 3,
        newTeamRemindActivity: false,
        newTeamActivityDays: 3,
        createError: '',
        showCreateModal: false,
        filterText: urlParams.get('q') || '',
        filterMembers: initialMembers,
        filterSite: urlParams.get('site') || 'all',
        filterDomain: urlParams.get('domain') || 'all',

        init() {
            this.$watch('filterText', () => this.syncFiltersToUrl());
            this.$watch('filterMembers', () => this.syncFiltersToUrl());
            this.$watch('filterSite', () => this.syncFiltersToUrl());
            this.$watch('filterDomain', () => this.syncFiltersToUrl());
        },

        syncFiltersToUrl() {
            const params = new URLSearchParams(window.location.search);
            if (this.filterText) {
                params.set('q', this.filterText);
            } else {
                params.delete('q');
            }
            if (this.filterMembers && this.filterMembers !== 'all') {
                params.set('members', this.filterMembers);
            } else {
                params.delete('members');
            }
            if (this.filterSite && this.filterSite !== 'all') {
                params.set('site', this.filterSite);
            } else {
                params.delete('site');
            }
            if (this.filterDomain && this.filterDomain !== 'all') {
                params.set('domain', this.filterDomain);
            } else {
                params.delete('domain');
            }
            const qs = params.toString();
            const nextUrl = window.location.pathname + (qs ? '?' + qs : '') + window.location.hash;
            window.history.replaceState(null, '', nextUrl);
        },

        get totalCount() {
            return (this.teams || []).length;
        },

        get filteredCount() {
            return (this.teams || []).filter(t => this.matchesTeam(t)).length;
        },

        resetFilters() {
            this.filterText = '';
            this.filterMembers = 'all';
            this.filterSite = 'all';
            this.filterDomain = 'all';
            this.syncFiltersToUrl();
        },

        matchesTeam(teamOrName, memberCount) {
            let t = null;
            if (typeof teamOrName === 'object' && teamOrName !== null) {
                t = teamOrName;
            } else if (typeof teamOrName === 'number') {
                t = (this.teams || []).find(item => {
                    const tid = (item.Team && (item.Team.id || item.Team.ID)) || (item.team && (item.team.id || item.team.ID));
                    return tid === teamOrName;
                });
            } else {
                // Look up by team name string
                t = (this.teams || []).find(item => {
                    const name = (item.Team && (item.Team.name || item.Team.Name)) || (item.team && (item.team.name || item.team.Name));
                    return name === teamOrName;
                });
            }

            if (!t) {
                // Fallback to basic string check if team not found in this.teams
                const q = (this.filterText || '').trim().toLowerCase();
                if (q && typeof teamOrName === 'string' && !teamOrName.toLowerCase().includes(q)) return false;
                if (this.filterMembers === 'with' && memberCount <= 0) return false;
                if (this.filterMembers === 'empty' && memberCount > 0) return false;
                return true;
            }

            const team = t.Team || t.team || {};
            const members = t.Members || t.members || [];
            const leaders = t.Leaders || t.leaders || [];
            const activeMembers = members.filter(m => !m.left_at && !m.LeftAt);
            const activeMemberCount = activeMembers.length;

            // 1. Members filter
            if (this.filterMembers === 'with' && activeMemberCount <= 0) return false;
            if (this.filterMembers === 'empty' && activeMemberCount > 0) return false;

            // 2. Domain filter
            if (this.filterDomain !== 'all') {
                const domainId = team.domain_id || team.DomainID || 0;
                if (this.filterDomain === 'none') {
                    if (domainId !== 0) return false;
                } else {
                    if (domainId !== parseInt(this.filterDomain, 10)) return false;
                }
            }

            // 3. Site filter
            if (this.filterSite !== 'all') {
                if (this.filterSite === 'unassigned') {
                    const hasUnassigned = activeMembers.some(m => {
                        const sid = m.site_id || m.SiteID || 0;
                        return sid === 0;
                    });
                    if (!hasUnassigned) return false;
                } else {
                    const targetSiteId = parseInt(this.filterSite, 10);
                    const hasSite = activeMembers.some(m => {
                        const sid = m.site_id || m.SiteID || 0;
                        return sid === targetSiteId;
                    });
                    if (!hasSite) return false;
                }
            }

            // 4. Search text filter
            const q = (this.filterText || '').trim().toLowerCase();
            if (q) {
                const name = (team.name || team.Name || '').toLowerCase();
                const jiraKey = (team.jira_space_key || team.JiraSpaceKey || '').toLowerCase();
                const matchTeam = name.includes(q) || jiraKey.includes(q);
                const matchMember = members.some(m =>
                    (m.name || m.Name || '').toLowerCase().includes(q) ||
                    (m.email || m.Email || '').toLowerCase().includes(q)
                );
                const matchLeader = leaders.some(l =>
                    (l.name || l.Name || '').toLowerCase().includes(q) ||
                    (l.email || l.Email || '').toLowerCase().includes(q)
                );
                if (!matchTeam && !matchMember && !matchLeader) return false;
            }

            return true;
        },

        matchesTeamById(teamId) {
            return this.matchesTeam(parseInt(teamId, 10));
        },

        matchesMemberSite(memberSiteId) {
            if (this.filterSite === 'all') return true;
            const sid = parseInt(memberSiteId, 10) || 0;
            if (this.filterSite === 'unassigned') {
                return sid === 0;
            }
            return sid === parseInt(this.filterSite, 10);
        },

        getGroupedSites(searchText) {
            const q = (searchText || '').trim().toLowerCase();
            const filtered = (this.sites || []).filter(s => {
                if (!q) return true;
                const name = (s.name || '').toLowerCase();
                const code = (s.country_code || '').toLowerCase();
                const country = (this.countriesCatalog || []).find(c => c.code.toLowerCase() === code);
                const countryName = country ? (country.name || '').toLowerCase() : '';
                return name.includes(q) || code.includes(q) || countryName.includes(q);
            });

            const groups = {};
            for (const s of filtered) {
                const code = (s.country_code || '').toUpperCase().trim();
                if (!groups[code]) {
                    const country = (this.countriesCatalog || []).find(c => c.code.toUpperCase() === code);
                    groups[code] = {
                        country: code,
                        countryName: country ? country.name : (code || 'Autres'),
                        flag: country ? country.flag : '',
                        sites: []
                    };
                }
                groups[code].sites.push(s);
            }

            return Object.values(groups).sort((a, b) => {
                if (!a.country) return 1;
                if (!b.country) return -1;
                return (a.countryName || a.country).localeCompare(b.countryName || b.country);
            });
        },

        getCountryFlag(code) {
            if (!code) return '';
            const c = (this.countriesCatalog || []).find(item => item.code.toUpperCase() === code.toUpperCase());
            if (c && c.flag) return c.flag;
            if (code.length === 2) {
                try {
                    return String.fromCodePoint(...[...code.toUpperCase()].map(ch => 0x1F1E6 + ch.charCodeAt(0) - 65));
                } catch (e) {
                    return '';
                }
            }
            return '';
        },

        async setMemberSite(teamId, userId, siteId) {
            try {
                const r = await fetch(`/admin/teams/${teamId}/members/${userId}/site`, {
                    method: 'PUT',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ site_id: parseInt(siteId) || 0 })
                });
                if (r.ok) {
                    const data = await r.json().catch(() => ({}));
                    const updatedSiteId = data.site_id || 0;
                    const updatedSiteName = data.site_name || '';
                    const updatedCountry = data.site_country_code || '';

                    if (this.allUsers) {
                        const u = this.allUsers.find(user => (user.id || user.ID) === userId);
                        if (u) {
                            u.site_id = updatedSiteId;
                            u.site_name = updatedSiteName;
                            u.site_country_code = updatedCountry;
                        }
                    }

                    if (this.teams) {
                        for (const t of this.teams) {
                            const members = t.Members || t.members || [];
                            for (const m of members) {
                                if ((m.id || m.ID) === userId) {
                                    m.site_id = updatedSiteId;
                                    m.SiteID = updatedSiteId;
                                    m.site_name = updatedSiteName;
                                    m.SiteName = updatedSiteName;
                                    m.site_country_code = updatedCountry;
                                    m.SiteCountryCode = updatedCountry;
                                }
                            }
                        }
                    }

                    window.dispatchEvent(new CustomEvent('user-site-updated', {
                        detail: {
                            userId: userId,
                            siteId: updatedSiteId,
                            siteName: updatedSiteName,
                            siteCountryCode: updatedCountry
                        }
                    }));
                    return data;
                } else {
                    const d = await r.json().catch(() => ({}));
                    alert(d.error || 'Erreur lors de la mise à jour du site');
                    window.dispatchEvent(new CustomEvent('user-site-error', { detail: { userId: userId } }));
                    return null;
                }
            } catch (err) {
                alert('Erreur réseau lors de la mise à jour du site');
                window.dispatchEvent(new CustomEvent('user-site-error', { detail: { userId: userId } }));
                return null;
            }
        },

        async createTeam() {
            this.createError = '';
            if (!this.newTeamName.trim()) {
                this.createError = _t['teams.error_name_required'] || 'Name is required';
                return;
            }
            const r = await fetch('/admin/teams', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    name: this.newTeamName.trim(),
                    jira_space_key: this.newTeamJiraKey.trim(),
                    timesheets_managed_manually: this.newTeamManual,
                    require_activity_comment: this.newTeamRequireComment,
                    domain_id: parseInt(this.newTeamDomainId) || 0,
                    remind_presence: this.newTeamRemindPresence,
                    presence_reminder_days: parseInt(this.newTeamPresenceDays) || 3,
                    remind_activity: this.newTeamRemindActivity,
                    activity_reminder_days: parseInt(this.newTeamActivityDays) || 3
                })
            });
            if (r.ok) {
                const data = await r.json().catch(() => ({}));
                if (data.id && this.newTeamLeaderIds.length > 0) {
                    await fetch(`/api/admin/teams/${data.id}/leaders`, {
                        method: 'PUT',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({ user_ids: this.newTeamLeaderIds })
                    });
                }
                this.showCreateModal = false;
                window.location.reload();
                return;
            }
            try {
                const d = await r.json();
                this.createError = _t[d.error] || d.error || 'Error';
            } catch (e) {
                this.createError = 'Error';
            }
        },

        async saveTeamDetails(id, name, jiraSpaceKey, timesheetsManagedManually, requireActivityComment, domainId, leaderIds, remindPresence, presenceDays, remindActivity, activityDays) {
            await fetch(`/admin/teams/${id}`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    name,
                    jira_space_key: (jiraSpaceKey || '').trim(),
                    timesheets_managed_manually: !!timesheetsManagedManually,
                    require_activity_comment: !!requireActivityComment,
                    domain_id: parseInt(domainId) || 0,
                    remind_presence: !!remindPresence,
                    presence_reminder_days: parseInt(presenceDays) || 0,
                    remind_activity: !!remindActivity,
                    activity_reminder_days: parseInt(activityDays) || 0
                })
            });
            if (Array.isArray(leaderIds)) {
                await fetch(`/api/admin/teams/${id}/leaders`, {
                    method: 'PUT',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ user_ids: leaderIds })
                });
            }
            window.location.reload();
        },

        async triggerTeamReminders(teamId, teamName) {
            const confirmMsg = (_t['teams.trigger_reminders_confirm'] || 'Trigger reminder notifications for this team now?');
            if (!confirm(confirmMsg)) return;
            try {
                const r = await fetch(`/api/admin/teams/${teamId}/trigger-reminders`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' }
                });
                if (r.ok) {
                    const data = await r.json();
                    const pCount = data.presence_sent || 0;
                    const aCount = data.activity_sent || 0;
                    const tpl = _t['teams.trigger_reminders_result'] || 'Reminders sent: %d presence, %d activity.';
                    const msg = tpl.replace('%d', pCount).replace('%d', aCount);
                    alert(msg);
                } else {
                    const errData = await r.json().catch(() => ({}));
                    alert(errData.error || 'Error triggering reminders');
                }
            } catch (e) {
                alert('Network error while triggering reminders');
            }
        },

        async deleteTeam(id) {
            await fetch(`/admin/teams/${id}`, { method: 'DELETE' });
            window.location.reload();
        },

        async addMember(teamId, userId) {
            await fetch(`/admin/teams/${teamId}/members`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ user_id: parseInt(userId) })
            });
            window.location.reload();
        },

        async preprovisionMember(teamId, email) {
            const trimmed = (email || '').trim().toLowerCase();
            if (!trimmed || !trimmed.includes('@')) return;
            try {
                const resp = await fetch(`/api/admin/teams/${teamId}/preprovision-member`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ email: trimmed })
                });
                if (resp.ok) {
                    window.location.reload();
                } else {
                    const data = await resp.json().catch(() => ({}));
                    alert(data.error || (_t['teams.preprovision_error'] || 'Error during pre-provisioning'));
                }
            } catch (err) {
                alert(_t['users.network_error'] || 'Network error');
            }
        },

        async removeMember(teamId, userId) {
            if (!confirm(_t['teams.remove_member_confirm'] || 'Remove this member from the team?')) return;
            await fetch(`/admin/teams/${teamId}/members/${userId}`, { method: 'DELETE' });
            window.location.reload();
        },

        async setLeftAt(teamId, userId, leftAt) {
            await fetch(`/admin/teams/${teamId}/members/${userId}/left-at`, {
                method: 'PATCH',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ left_at: leftAt })
            });
            window.location.reload();
        },

        async clearLeftAt(teamId, userId) {
            await fetch(`/admin/teams/${teamId}/members/${userId}/left-at`, {
                method: 'PATCH',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ left_at: null })
            });
            window.location.reload();
        }
    };
}

// ============================================================
// Admin: Sites management
// ============================================================
function sitesAdmin(initialSites) {
    let sites = initialSites;
    if (!sites) {
        const el = document.getElementById('sites-json-data');
        if (el && el.textContent) {
            try { sites = JSON.parse(el.textContent); } catch (e) { sites = []; }
        }
    }
    let allFloorplans = [];
    const fpEl = document.getElementById('floorplans-json-data');
    if (fpEl && fpEl.textContent) {
        try { allFloorplans = JSON.parse(fpEl.textContent); } catch (e) { allFloorplans = []; }
    }
    let countriesCatalog = [];
    const cEl = document.getElementById('countries-json-data');
    if (cEl && cEl.textContent) {
        try { countriesCatalog = JSON.parse(cEl.textContent); } catch (e) { countriesCatalog = []; }
    }
    const urlParams = new URLSearchParams(window.location.search);
    const rawCorporate = urlParams.get('corporate') || 'all';
    const initialCorporate = ['all', 'corporate', 'non_corporate'].includes(rawCorporate) ? rawCorporate : 'all';
    const rawFloors = urlParams.get('floors') || 'all';
    const initialFloors = ['all', 'with', 'empty'].includes(rawFloors) ? rawFloors : 'all';

    return {
        sites: sites || [],
        allFloorplans: allFloorplans || [],
        countriesCatalog: countriesCatalog || [],
        filterText: urlParams.get('q') || '',
        filterCorporate: initialCorporate,
        filterFloors: initialFloors,
        showCreateModal: false,
        createError: '',
        newSiteName: '',
        newSiteCountryCode: '',
        newSiteNotCorporate: false,
        newSiteSeats: 0,
        newSiteFloorplanSearch: '',
        newSiteFloorplanIds: [],

        init() {
            this.$watch('filterText', () => this.syncFiltersToUrl());
            this.$watch('filterCorporate', () => this.syncFiltersToUrl());
            this.$watch('filterFloors', () => this.syncFiltersToUrl());
        },

        syncFiltersToUrl() {
            const params = new URLSearchParams(window.location.search);
            if (this.filterText) {
                params.set('q', this.filterText);
            } else {
                params.delete('q');
            }
            if (this.filterCorporate && this.filterCorporate !== 'all') {
                params.set('corporate', this.filterCorporate);
            } else {
                params.delete('corporate');
            }
            if (this.filterFloors && this.filterFloors !== 'all') {
                params.set('floors', this.filterFloors);
            } else {
                params.delete('floors');
            }
            const qs = params.toString();
            const nextUrl = window.location.pathname + (qs ? '?' + qs : '') + window.location.hash;
            window.history.replaceState(null, '', nextUrl);
        },

        get totalCount() {
            return (this.sites || []).length;
        },

        get filteredCount() {
            return (this.sites || []).filter(s => {
                const count = (s.floorplan_ids || s.floorplans || []).length;
                return this.matchesSite(s.name, s.country_code, s.not_corporate_site, count);
            }).length;
        },

        resetFilters() {
            this.filterText = '';
            this.filterCorporate = 'all';
            this.filterFloors = 'all';
            this.syncFiltersToUrl();
        },

        matchesSite(name, countryCode, notCorporate, floorCount) {
            if (this.filterText) {
                const q = this.filterText.toLowerCase();
                const n = (name || '').toLowerCase();
                const c = (countryCode || '').toLowerCase();
                if (!n.includes(q) && !c.includes(q)) return false;
            }
            if (this.filterCorporate === 'corporate' && notCorporate) return false;
            if (this.filterCorporate === 'non_corporate' && !notCorporate) return false;
            if (this.filterFloors === 'with' && floorCount <= 0) return false;
            if (this.filterFloors === 'empty' && floorCount > 0) return false;
            return true;
        },

        isCountryInList(currentStr, code) {
            if (!currentStr || !code) return false;
            return currentStr.trim().toUpperCase() === code.trim().toUpperCase();
        },

        toggleCountryInList(currentStr, code) {
            if (!code) return '';
            const target = code.trim().toUpperCase();
            return (currentStr || '').trim().toUpperCase() === target ? '' : target;
        },

        async createSite() {
            this.createError = '';
            if (!this.newSiteName.trim()) {
                this.createError = _t['sites.error_name_required'] || 'Name is required';
                return;
            }
            const r = await fetch('/admin/sites', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    name: this.newSiteName.trim(),
                    country_code: (this.newSiteCountryCode || '').trim().toUpperCase(),
                    not_corporate_site: !!this.newSiteNotCorporate,
                    seats: parseInt(this.newSiteSeats || 0, 10),
                    floorplan_ids: this.newSiteFloorplanIds
                })
            });
            if (r.ok) {
                this.showCreateModal = false;
                window.location.reload();
                return;
            }
            try {
                const d = await r.json();
                this.createError = _t[d.error] || d.error || 'Error';
            } catch (e) {
                this.createError = 'Error';
            }
        },

        async saveSiteDetails(id, name, countryCode, notCorporate, seats, floorplanIds) {
            await fetch(`/admin/sites/${id}`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    name: (name || '').trim(),
                    country_code: (countryCode || '').trim(),
                    not_corporate_site: !!notCorporate,
                    seats: parseInt(seats || 0, 10),
                    floorplan_ids: floorplanIds || []
                })
            });
            window.location.reload();
        },

        async deleteSite(id) {
            await fetch(`/admin/sites/${id}`, { method: 'DELETE' });
            window.location.reload();
        }
    };
}

// ============================================================
// Admin: Domains management
// ============================================================
function domainsAdmin(initialDomains) {
    let domains = initialDomains;
    if (!domains) {
        const el = document.getElementById('admin-domains-data');
        if (el && el.textContent) {
            try { domains = JSON.parse(el.textContent); } catch (e) { domains = []; }
        }
    }
    let allUsers = window.allUsersForDomains || [];
    const usersEl = document.getElementById('admin-domains-users-data');
    if (usersEl && usersEl.textContent) {
        try { allUsers = JSON.parse(usersEl.textContent); } catch (e) { }
    }
    let allTeams = window.allTeamsForDomains || [];
    const teamsEl = document.getElementById('admin-domains-teams-data');
    if (teamsEl && teamsEl.textContent) {
        try { allTeams = JSON.parse(teamsEl.textContent); } catch (e) { }
    }
    const urlParams = new URLSearchParams(window.location.search);
    const rawManagers = urlParams.get('managers') || 'all';
    const initialManagers = ['all', 'with', 'empty'].includes(rawManagers) ? rawManagers : 'all';
    const rawTeams = urlParams.get('teams') || 'all';
    const initialTeams = ['all', 'with', 'empty'].includes(rawTeams) ? rawTeams : 'all';

    return {
        domains: domains || [],
        showModal: false,
        editId: null,
        form: { name: '', manager_ids: [], team_ids: [] },
        managerSearch: '',
        teamSearch: '',
        formError: '',
        filterText: urlParams.get('q') || '',
        filterManagers: initialManagers,
        filterTeams: initialTeams,

        init() {
            this.$watch('filterText', () => this.syncFiltersToUrl());
            this.$watch('filterManagers', () => this.syncFiltersToUrl());
            this.$watch('filterTeams', () => this.syncFiltersToUrl());
        },

        syncFiltersToUrl() {
            const params = new URLSearchParams(window.location.search);
            if (this.filterText) {
                params.set('q', this.filterText);
            } else {
                params.delete('q');
            }
            if (this.filterManagers && this.filterManagers !== 'all') {
                params.set('managers', this.filterManagers);
            } else {
                params.delete('managers');
            }
            if (this.filterTeams && this.filterTeams !== 'all') {
                params.set('teams', this.filterTeams);
            } else {
                params.delete('teams');
            }
            const qs = params.toString();
            const nextUrl = window.location.pathname + (qs ? '?' + qs : '') + window.location.hash;
            window.history.replaceState(null, '', nextUrl);
        },

        get totalCount() {
            return (this.domains || []).length;
        },

        get filteredCount() {
            return (this.domains || []).filter(d => this.matchesDomain(d)).length;
        },

        resetFilters() {
            this.filterText = '';
            this.filterManagers = 'all';
            this.filterTeams = 'all';
            this.syncFiltersToUrl();
        },

        matchesDomain(domainOrId) {
            let d = domainOrId;
            if (typeof domainOrId === 'number') {
                d = (this.domains || []).find(item => item && item.Domain && item.Domain.id === domainOrId);
            }
            if (!d || !d.Domain) return true;
            const managers = d.Managers || [];
            const teams = d.Teams || [];
            const q = this.filterText.trim().toLowerCase();
            if (q) {
                const nameMatch = (d.Domain.name || '').toLowerCase().includes(q);
                const mgrMatch = managers.some(u =>
                    (u.name || '').toLowerCase().includes(q) || (u.email || '').toLowerCase().includes(q)
                );
                const teamMatch = teams.some(t => (t.name || '').toLowerCase().includes(q));
                if (!nameMatch && !mgrMatch && !teamMatch) return false;
            }
            if (this.filterManagers === 'with' && managers.length === 0) return false;
            if (this.filterManagers === 'empty' && managers.length > 0) return false;
            if (this.filterTeams === 'with' && teams.length === 0) return false;
            if (this.filterTeams === 'empty' && teams.length > 0) return false;
            return true;
        },

        userName(id) {
            const u = (allUsers || []).find(u => u.id === id);
            return u ? u.name : id;
        },

        teamName(id) {
            const t = (allTeams || []).find(t => t.id === id);
            return t ? t.name : id;
        },

        get filteredManagerCandidates() {
            const q = this.managerSearch.trim().toLowerCase();
            return (allUsers || []).filter(u =>
                !this.form.manager_ids.includes(u.id) &&
                (q === '' || u.name.toLowerCase().includes(q) || u.email.toLowerCase().includes(q))
            );
        },

        get filteredTeamCandidates() {
            const q = this.teamSearch.trim().toLowerCase();
            return (allTeams || []).filter(t =>
                !this.form.team_ids.includes(t.id) &&
                (q === '' || t.name.toLowerCase().includes(q))
            );
        },

        openCreateModal() {
            this.editId = null;
            this.form = { name: '', manager_ids: [], team_ids: [] };
            this.managerSearch = '';
            this.teamSearch = '';
            this.formError = '';
            this.showModal = true;
        },

        openEditModal(d) {
            this.editId = d.Domain.id;
            this.form = {
                name: d.Domain.name,
                manager_ids: (d.Managers || []).map(u => u.id),
                team_ids: (d.Teams || []).map(t => t.id)
            };
            this.managerSearch = '';
            this.teamSearch = '';
            this.formError = '';
            this.showModal = true;
        },

        async save() {
            this.formError = '';
            if (!this.form.name.trim()) {
                this.formError = 'Name is required';
                return;
            }
            const url = this.editId ? `/admin/domains/${this.editId}` : '/admin/domains';
            const method = this.editId ? 'PUT' : 'POST';
            const r = await fetch(url, {
                method,
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    name: this.form.name.trim(),
                    manager_ids: this.form.manager_ids,
                    team_ids: this.form.team_ids
                })
            });
            if (r.ok) {
                this.showModal = false;
                window.location.reload();
                return;
            }
            try {
                const d = await r.json();
                this.formError = d.error || 'Error';
            } catch (e) {
                this.formError = 'Error';
            }
        },

        async deleteDomain(id) {
            await fetch(`/admin/domains/${id}`, { method: 'DELETE' });
            window.location.reload();
        }
    };
}

// ============================================================
// Admin: General settings — live environment variable editing
// ============================================================
function envVarsAdmin(initialVars) {
    return {
        vars: initialVars || [],
        editingKey: null,
        editValue: '',
        envError: '',

        isSensitive(key) {
            const u = (key || '').toUpperCase();
            return u.includes('PASSWORD') || u.includes('SECRET') || u.includes('TOKEN') || u.includes('KEY') || u.includes('CREDENTIAL') || u.includes('AUTH') || u === 'SMTP_URL';
        },

        startEdit(v) {
            this.editingKey = v.Key;
            this.editValue = this.isSensitive(v.Key) ? '' : v.Value;
            this.envError = '';
        },

        cancelEdit() {
            this.editingKey = null;
            this.envError = '';
        },

        async saveEdit(v) {
            this.envError = '';
            const r = await fetch('/admin/settings/env', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ key: v.Key, value: this.editValue })
            });
            if (r.ok) {
                if (this.isSensitive(v.Key) && this.editValue !== '') {
                    const last3 = this.editValue.length <= 3 ? this.editValue : this.editValue.slice(-3);
                    v.Value = '••••••••' + last3;
                } else {
                    v.Value = this.editValue;
                }
                this.editingKey = null;
                return;
            }
            try {
                const d = await r.json();
                this.envError = d.error || 'Error';
            } catch (e) {
                this.envError = 'Error';
            }
        }
    };
}

// ============================================================
// Admin: Status management
// ============================================================
function statusAdmin(initialStatuses) {
    const urlParams = new URLSearchParams(window.location.search);
    const rawBillable = urlParams.get('billable') || 'all';
    const initialBillable = ['all', '1', '0'].includes(rawBillable) ? rawBillable : 'all';
    const rawOnSite = urlParams.get('on_site') || 'all';
    const initialOnSite = ['all', '1', '0'].includes(rawOnSite) ? rawOnSite : 'all';
    const rawEnabled = urlParams.get('enabled') || 'all';
    const initialEnabled = ['all', '1', '0'].includes(rawEnabled) ? rawEnabled : 'all';
    const rawShowAs = urlParams.get('show_as') || 'all';
    const initialShowAs = ['all', 'workingElsewhere', 'oof', 'busy', 'free', 'tentative', 'none'].includes(rawShowAs) ? rawShowAs : 'all';

    return {
        statuses: initialStatuses || [],
        newName: '',
        newColor: '#3b82f6',
        newOrder: 0,
        newBillable: false,
        newOnSite: false,
        newShowAs: 'none',
        createError: '',
        showCreateModal: false,
        filterText: urlParams.get('q') || '',
        filterBillable: initialBillable,
        filterOnSite: initialOnSite,
        filterEnabled: initialEnabled,
        filterShowAs: initialShowAs,

        init() {
            this.$watch('filterText', () => this.syncFiltersToUrl());
            this.$watch('filterBillable', () => this.syncFiltersToUrl());
            this.$watch('filterOnSite', () => this.syncFiltersToUrl());
            this.$watch('filterEnabled', () => this.syncFiltersToUrl());
            this.$watch('filterShowAs', () => this.syncFiltersToUrl());
        },

        syncFiltersToUrl() {
            const params = new URLSearchParams(window.location.search);
            if (this.filterText) {
                params.set('q', this.filterText);
            } else {
                params.delete('q');
            }
            if (this.filterBillable && this.filterBillable !== 'all') {
                params.set('billable', this.filterBillable);
            } else {
                params.delete('billable');
            }
            if (this.filterOnSite && this.filterOnSite !== 'all') {
                params.set('on_site', this.filterOnSite);
            } else {
                params.delete('on_site');
            }
            if (this.filterEnabled && this.filterEnabled !== 'all') {
                params.set('enabled', this.filterEnabled);
            } else {
                params.delete('enabled');
            }
            if (this.filterShowAs && this.filterShowAs !== 'all') {
                params.set('show_as', this.filterShowAs);
            } else {
                params.delete('show_as');
            }
            const qs = params.toString();
            const nextUrl = window.location.pathname + (qs ? '?' + qs : '') + window.location.hash;
            window.history.replaceState(null, '', nextUrl);
        },

        get totalCount() {
            return this.statuses.length;
        },

        get filteredCount() {
            return this.statuses.filter(s => this.matchesStatus(s.name, s.billable, s.on_site, s.disabled, s.show_as)).length;
        },

        resetFilters() {
            this.filterText = '';
            this.filterBillable = 'all';
            this.filterOnSite = 'all';
            this.filterEnabled = 'all';
            this.filterShowAs = 'all';
            this.syncFiltersToUrl();
        },

        openCreateModal() {
            this.newName = '';
            this.newColor = '#3b82f6';
            this.newOrder = 0;
            this.newBillable = false;
            this.newOnSite = false;
            this.newShowAs = 'none';
            this.createError = '';
            this.showCreateModal = true;
        },

        matchesStatus(name, billable, onSite, disabled, showAs) {
            const q = this.filterText.trim().toLowerCase();
            if (q && !(name || '').toLowerCase().includes(q)) return false;
            if (this.filterBillable === '1' && !billable) return false;
            if (this.filterBillable === '0' && billable) return false;
            if (this.filterOnSite === '1' && !onSite) return false;
            if (this.filterOnSite === '0' && onSite) return false;
            if (this.filterEnabled === '1' && disabled) return false;
            if (this.filterEnabled === '0' && !disabled) return false;
            if (this.filterShowAs !== 'all' && (showAs || 'none') !== this.filterShowAs) return false;
            return true;
        },

        async createStatus() {
            this.createError = '';
            if (!this.newName || !this.newColor) { this.createError = 'Name and color are required'; return; }
            const resp = await fetch('/admin/statuses', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ name: this.newName, color: this.newColor, sort_order: this.newOrder, billable: this.newBillable, on_site: this.newOnSite, show_as: this.newShowAs })
            });
            if (resp.ok) { this.showCreateModal = false; window.location.reload(); }
            else { const d = await resp.json(); this.createError = d.error || 'Error'; }
        },

        async updateStatus(id, name, color, billable, onSite, sortOrder, showAs) {
            const resp = await fetch(`/admin/statuses/${id}`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ name, color, billable, on_site: onSite, sort_order: sortOrder, show_as: showAs })
            });
            if (!resp.ok) {
                const d = await resp.json().catch(() => ({}));
                alert(d.error || 'Update failed');
                return;
            }
            window.location.reload();
        },

        async deleteStatus(id) {
            const resp = await fetch(`/admin/statuses/${id}`, { method: 'DELETE' });
            if (!resp.ok) {
                const d = await resp.json();
                const msg = _t[d.error] || d.error || 'Error';
                alert(msg);
                return;
            }
            window.location.reload();
        },

        async toggleDisabled(id, disabled) {
            await fetch(`/admin/statuses/${id}/disabled`, {
                method: 'PATCH',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ disabled })
            });
            window.location.reload();
        }
    };
}

// ============================================================
// Notification Toasts (Alpine.js component)
// ============================================================
function notificationToasts(initialNotifs) {
    let notifs = initialNotifs;
    if (!notifs) {
        const el = document.getElementById('notifications-json-data');
        if (el && el.textContent) {
            try { notifs = JSON.parse(el.textContent); } catch (e) { notifs = []; }
        }
    }
    return {
        notifs: notifs || [],
        formatDate(dtStr) {
            if (!dtStr) return '';
            try {
                const d = new Date(dtStr);
                return d.toLocaleDateString() + ' ' + d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
            } catch (e) {
                return dtStr;
            }
        },
        getTitle(notif) {
            if (!notif) return '';
            if (notif.type === 'team_added' && typeof _t !== 'undefined' && _t['notifications.team_added_title']) {
                return _t['notifications.team_added_title'];
            }
            if (notif.type === 'reminder_presence' && typeof _t !== 'undefined' && _t['notifications.reminder_presence_title']) {
                return _t['notifications.reminder_presence_title'];
            }
            if (notif.type === 'reminder_activity' && typeof _t !== 'undefined' && _t['notifications.reminder_activity_title']) {
                return _t['notifications.reminder_activity_title'];
            }
            return notif.title || '';
        },
        getMessage(notif) {
            if (!notif) return '';
            if (notif.type === 'team_added' && typeof _t !== 'undefined' && _t['notifications.team_added_msg']) {
                const tpl = _t['notifications.team_added_msg'];
                const team = notif.link || '';
                const actor = notif.actor_name || 'Admin';
                if (team) {
                    const parts = tpl.split('%s');
                    if (parts.length === 3) {
                        return parts[0] + team + parts[1] + actor + parts[2];
                    }
                }
            }
            if (notif.type === 'reminder_presence' && typeof _t !== 'undefined' && _t['notifications.reminder_presence_msg']) {
                const match = notif.message ? notif.message.match(/\d+/) : null;
                const days = match ? match[0] : '1';
                return _t['notifications.reminder_presence_msg'].replace('%d', days);
            }
            if (notif.type === 'reminder_activity' && typeof _t !== 'undefined' && _t['notifications.reminder_activity_msg']) {
                const match = notif.message ? notif.message.match(/\d+/) : null;
                const days = match ? match[0] : '1';
                return _t['notifications.reminder_activity_msg'].replace('%d', days);
            }
            return notif.message || '';
        },
        async ack(id) {
            try {
                const resp = await fetch('/api/notifications/' + id + '/ack', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' }
                });
                if (resp.ok) {
                    const idx = this.notifs.findIndex(n => n.id === id);
                    if (idx !== -1) {
                        this.notifs[idx].acknowledged = true;
                    }
                }
            } catch (err) {
                console.error('Error acknowledging notification:', err);
            }
        }
    };
}

// ============================================================
// Projects Activities Synthetic Report (Alpine.js)
// ============================================================
function activitiesReportApp() {
    return {
        activities: [],
        jiraBaseURL: '',
        filterDateFrom: '',
        filterDateTo: '',
        dateFrom: '',
        dateTo: '',
        isRange: false,
        year: new Date().getFullYear(),
        month: new Date().getMonth() + 1,
        selectedDomainID: 0,
        selectedTeamID: 0,
        allTeamsMode: false,

        filterUser: '',
        filterType: '',
        filterDomainCC: '',
        filterIssueType: '',
        filterEpic: '',
        filterRef: '',
        filterComment: '',
        epicSortCol: 'days',
        epicSortDir: 'desc',
        expandedEpics: {},
        jiraSortCol: 'days',
        jiraSortDir: 'desc',
        collabSortCol: 'totalDays',
        collabSortDir: 'desc',
        expandedTickets: {},
        showDetail: false,

        init() {
            const el = document.getElementById('activities-report-data');
            if (el) {
                try {
                    const data = JSON.parse(el.textContent || '{}');
                    this.activities = Array.isArray(data.activities) ? data.activities : [];
                    this.jiraBaseURL = data.jiraBaseURL || '';
                    this.filterDateFrom = data.filterDateFrom || '';
                    this.filterDateTo = data.filterDateTo || '';
                    this.dateFrom = this.filterDateFrom;
                    this.dateTo = this.filterDateTo;
                    this.isRange = !!data.isRange;
                    this.year = data.year || this.year;
                    this.month = data.month || this.month;
                    this.selectedDomainID = data.selectedDomainID || 0;
                    this.selectedTeamID = data.selectedTeamID || 0;
                    this.allTeamsMode = !!data.allTeamsMode;
                } catch (e) {
                    console.error('Failed to parse activities report data:', e);
                }
            }
            const params = new URLSearchParams(window.location.search);
            this.filterUser = params.get('user') || '';
            this.filterType = params.get('type') || '';
            this.filterDomainCC = params.get('domain_cc') || '';
            this.filterIssueType = params.get('issue_type') || '';
            this.filterEpic = params.get('epic') || '';
            this.filterRef = params.get('ref') || '';
            this.filterComment = params.get('comment') || '';
            this.$nextTick(() => {
                const dccSel = document.getElementById('filter-domain-cc');
                if (dccSel && this.filterDomainCC) {
                    dccSel.value = this.filterDomainCC;
                }
                const itSel = document.getElementById('filter-issue-type');
                if (itSel && this.filterIssueType) {
                    itSel.value = this.filterIssueType;
                }
                const epSel = document.getElementById('filter-epic');
                if (epSel && this.filterEpic) {
                    epSel.value = this.filterEpic;
                }
            });
        },

        get hasActiveFilters() {
            return !!(this.filterUser.trim() || this.filterType || this.filterDomainCC || this.filterIssueType || this.filterEpic || this.filterRef.trim() || this.filterComment.trim());
        },

        get availableDomainCCs() {
            const set = new Set();
            for (const a of this.activities) {
                const v = (a.jira_domain_cc || '').trim();
                if (v) set.add(v);
            }
            return Array.from(set).sort((a, b) => a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' }));
        },

        get hasEmptyDomainCC() {
            return this.activities.some((a) => !(a.jira_domain_cc || '').trim());
        },

        get availableIssueTypes() {
            const set = new Set();
            for (const a of this.activities) {
                if (a.activity_type !== 'jira') continue;
                const v = (a.jira_issue_type || '').trim();
                if (v) set.add(v);
            }
            return Array.from(set).sort((a, b) => a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' }));
        },

        get hasEmptyIssueType() {
            return this.activities.some((a) => a.activity_type === 'jira' && !(a.jira_issue_type || '').trim());
        },

        get availableEpics() {
            const byKey = new Map();
            for (const a of this.activities) {
                if (a.activity_type !== 'jira') continue;
                const k = (a.jira_epic_key || '').trim();
                if (!k) continue;
                const t = (a.jira_epic_title || '').trim();
                const cur = byKey.get(k);
                if (!cur || (!cur.title && t)) {
                    byKey.set(k, { key: k, title: t });
                }
            }
            return Array.from(byKey.values())
                .sort((a, b) => a.key.localeCompare(b.key, undefined, { numeric: true, sensitivity: 'base' }))
                .map((ep) => ({
                    key: ep.key,
                    title: ep.title,
                    label: ep.title ? (ep.key + ' — ' + ep.title) : ep.key
                }));
        },

        get hasEmptyEpic() {
            return this.activities.some((a) => a.activity_type === 'jira' && !(a.jira_epic_key || '').trim());
        },

        syncFiltersToURL() {
            const url = new URL(window.location.href);
            const setOrDel = (key, val) => {
                const v = (val || '').trim();
                if (v) {
                    url.searchParams.set(key, v);
                } else {
                    url.searchParams.delete(key);
                }
            };
            setOrDel('user', this.filterUser);
            setOrDel('type', this.filterType);
            setOrDel('domain_cc', this.filterDomainCC);
            setOrDel('issue_type', this.filterIssueType);
            setOrDel('epic', this.filterEpic);
            setOrDel('ref', this.filterRef);
            setOrDel('comment', this.filterComment);
            window.history.replaceState(null, '', url.toString());
        },

        appendFilterParams(params) {
            if (this.filterUser.trim()) params.set('user', this.filterUser.trim());
            if (this.filterType) params.set('type', this.filterType);
            if (this.filterDomainCC) params.set('domain_cc', this.filterDomainCC);
            if (this.filterIssueType) params.set('issue_type', this.filterIssueType);
            if (this.filterEpic) params.set('epic', this.filterEpic);
            if (this.filterRef.trim()) params.set('ref', this.filterRef.trim());
            if (this.filterComment.trim()) params.set('comment', this.filterComment.trim());
        },

        appendScopeParams(params) {
            if (this.selectedDomainID > 0) {
                params.set('domain', String(this.selectedDomainID));
            } else if (this.allTeamsMode) {
                params.set('team', 'all');
            } else if (this.selectedTeamID > 0) {
                params.set('team', String(this.selectedTeamID));
            }
        },

        buildReportURL(opts) {
            const params = new URLSearchParams();
            params.set('view', 'activities');
            if (opts && opts.scopeKind && opts.scopeValue) {
                params.set(opts.scopeKind, String(opts.scopeValue));
            } else {
                this.appendScopeParams(params);
            }
            if (opts && opts.resetRange) {
                params.set('year', String(this.year));
                params.set('month', String(this.month));
            } else if (opts && opts.dateFrom && opts.dateTo) {
                params.set('date_from', opts.dateFrom);
                params.set('date_to', opts.dateTo);
            } else if (opts && opts.year && opts.month) {
                params.set('year', String(opts.year));
                params.set('month', String(opts.month));
            } else if (this.isRange && this.filterDateFrom && this.filterDateTo) {
                params.set('date_from', this.filterDateFrom);
                params.set('date_to', this.filterDateTo);
            } else {
                params.set('year', String(this.year));
                params.set('month', String(this.month));
            }
            this.appendFilterParams(params);
            return '/admin/projects-report?' + params.toString();
        },

        changeScope(kind, id) {
            window.location.href = this.buildReportURL({ scopeKind: kind, scopeValue: id });
        },

        applyDateRange() {
            const from = (this.dateFrom || '').trim();
            const to = (this.dateTo || '').trim();
            if (!from && !to) {
                this.resetDateRange();
                return;
            }
            window.location.href = this.buildReportURL({
                dateFrom: from || to,
                dateTo: to || from
            });
        },

        resetDateRange() {
            window.location.href = this.buildReportURL({ resetRange: true });
        },

        navigatePeriod(periodOpts) {
            window.location.href = this.buildReportURL(periodOpts);
        },

        get filteredActivities() {
            const userQ = this.filterUser.trim().toLowerCase();
            const typeQ = this.filterType;
            const domainCCQ = this.filterDomainCC;
            const issueTypeQ = this.filterIssueType;
            const epicQ = this.filterEpic;
            const refQ = this.filterRef.trim().toLowerCase();
            const commentQ = this.filterComment.trim().toLowerCase();

            return this.activities.filter((a) => {
                if (userQ && !(a.user_name || '').toLowerCase().includes(userQ)) return false;
                if (typeQ && a.activity_type !== typeQ) return false;
                if (domainCCQ === '__empty__') {
                    if ((a.jira_domain_cc || '').trim()) return false;
                } else if (domainCCQ) {
                    if ((a.jira_domain_cc || '').trim() !== domainCCQ) return false;
                }
                if (issueTypeQ === '__empty__') {
                    if (a.activity_type !== 'jira' || (a.jira_issue_type || '').trim()) return false;
                } else if (issueTypeQ) {
                    if (a.activity_type !== 'jira' || (a.jira_issue_type || '').trim() !== issueTypeQ) return false;
                }
                if (epicQ === '__empty__') {
                    if (a.activity_type !== 'jira' || (a.jira_epic_key || '').trim()) return false;
                } else if (epicQ) {
                    if (a.activity_type !== 'jira' || (a.jira_epic_key || '').trim() !== epicQ) return false;
                }
                if (refQ) {
                    const refText = ((a.jira_key || '') + ' ' + (a.jira_title || '') + ' ' + (a.jira_epic_key || '') + ' ' + (a.jira_epic_title || '')).toLowerCase();
                    if (!refText.includes(refQ)) return false;
                }
                if (commentQ && !(a.comment || '').toLowerCase().includes(commentQ)) return false;
                return true;
            });
        },

        compareText(a, b, dir) {
            const sa = (a || '').trim();
            const sb = (b || '').trim();
            if (!sa && !sb) return 0;
            if (!sa) return 1;
            if (!sb) return -1;
            return sa.localeCompare(sb, undefined, { numeric: true, sensitivity: 'base' }) * (dir === 'asc' ? 1 : -1);
        },

        compareNum(a, b, dir) {
            const diff = (Number(a) || 0) - (Number(b) || 0);
            return dir === 'asc' ? diff : -diff;
        },

        sortTable(prefix, col, textCols) {
            const colKey = prefix + 'SortCol';
            const dirKey = prefix + 'SortDir';
            if (this[colKey] === col) {
                this[dirKey] = this[dirKey] === 'asc' ? 'desc' : 'asc';
            } else {
                this[colKey] = col;
                this[dirKey] = textCols.includes(col) ? 'asc' : 'desc';
            }
        },

        sortEpicsBy(col) {
            this.sortTable('epic', col, ['key', 'title']);
        },

        sortJiraBy(col) {
            this.sortTable('jira', col, ['key', 'title', 'issueType', 'epicKey', 'domainCC']);
        },

        sortCollabBy(col) {
            this.sortTable('collab', col, ['userName']);
        },

        ariaSort(activeCol, activeDir, col) {
            if (activeCol !== col) return 'none';
            return activeDir === 'asc' ? 'ascending' : 'descending';
        },

        get summary() {
            const rows = this.filteredActivities;
            let totalPct = 0;
            const byType = {
                jira: { pctSum: 0, entries: 0, days: 0, pct: 0 },
                servicenow: { pctSum: 0, entries: 0, days: 0, pct: 0 },
                other: { pctSum: 0, entries: 0, days: 0, pct: 0 }
            };
            const userIDs = new Set();
            const jiraKeys = new Set();

            for (const a of rows) {
                const p = Number(a.percentage) || 0;
                totalPct += p;
                if (a.user_id) userIDs.add(a.user_id);
                else if (a.user_name) userIDs.add(a.user_name);

                const t = byType[a.activity_type] ? a.activity_type : 'other';
                byType[t].pctSum += p;
                byType[t].entries += 1;
                if (t === 'jira') {
                    const key = (a.jira_key || '').trim();
                    if (key) jiraKeys.add(key);
                }
            }

            const totalDays = totalPct / 100;
            for (const t of ['jira', 'servicenow', 'other']) {
                byType[t].days = byType[t].pctSum / 100;
                byType[t].pct = totalPct > 0 ? (byType[t].pctSum / totalPct) * 100 : 0;
            }

            return {
                totalDays,
                totalEntries: rows.length,
                activeCollaborators: userIDs.size,
                jiraTicketCount: jiraKeys.size,
                jira: byType.jira,
                servicenow: byType.servicenow,
                other: byType.other
            };
        },

        issueTypeColor(name, idx) {
            const n = (name || '').trim().toLowerCase();
            if (!n) {
                return { bar: 'bg-slate-400 hover:bg-slate-500', dot: 'bg-slate-400', badge: 'bg-slate-100 text-slate-600', ring: 'ring-2 ring-slate-400 bg-slate-50' };
            }
            if (n.includes('bug') || n.includes('incident') || n.includes('defect')) {
                return { bar: 'bg-rose-500 hover:bg-rose-600', dot: 'bg-rose-500', badge: 'bg-rose-50 text-rose-700', ring: 'ring-2 ring-rose-500 bg-rose-50' };
            }
            if (n.includes('improv') || n.includes('enhanc')) {
                return { bar: 'bg-emerald-500 hover:bg-emerald-600', dot: 'bg-emerald-500', badge: 'bg-emerald-50 text-emerald-700', ring: 'ring-2 ring-emerald-500 bg-emerald-50' };
            }
            if (n.includes('story')) {
                return { bar: 'bg-blue-500 hover:bg-blue-600', dot: 'bg-blue-500', badge: 'bg-blue-50 text-blue-700', ring: 'ring-2 ring-blue-500 bg-blue-50' };
            }
            if (n.includes('epic')) {
                return { bar: 'bg-violet-500 hover:bg-violet-600', dot: 'bg-violet-500', badge: 'bg-violet-50 text-violet-700', ring: 'ring-2 ring-violet-500 bg-violet-50' };
            }
            if (n.includes('task')) {
                return { bar: 'bg-sky-500 hover:bg-sky-600', dot: 'bg-sky-500', badge: 'bg-sky-50 text-sky-700', ring: 'ring-2 ring-sky-500 bg-sky-50' };
            }
            if (n.includes('change') || n.includes('request') || n.includes('support')) {
                return { bar: 'bg-amber-500 hover:bg-amber-600', dot: 'bg-amber-500', badge: 'bg-amber-50 text-amber-700', ring: 'ring-2 ring-amber-500 bg-amber-50' };
            }
            const fallbacks = [
                { bar: 'bg-teal-500 hover:bg-teal-600', dot: 'bg-teal-500', badge: 'bg-teal-50 text-teal-700', ring: 'ring-2 ring-teal-500 bg-teal-50' },
                { bar: 'bg-indigo-500 hover:bg-indigo-600', dot: 'bg-indigo-500', badge: 'bg-indigo-50 text-indigo-700', ring: 'ring-2 ring-indigo-500 bg-indigo-50' },
                { bar: 'bg-orange-500 hover:bg-orange-600', dot: 'bg-orange-500', badge: 'bg-orange-50 text-orange-700', ring: 'ring-2 ring-orange-500 bg-orange-50' },
                { bar: 'bg-cyan-500 hover:bg-cyan-600', dot: 'bg-cyan-500', badge: 'bg-cyan-50 text-cyan-700', ring: 'ring-2 ring-cyan-500 bg-cyan-50' }
            ];
            return fallbacks[(idx || 0) % fallbacks.length];
        },

        get jiraIssueTypeBreakdown() {
            const rows = this.filteredActivities;
            const totalPct = rows.reduce((acc, a) => acc + (Number(a.percentage) || 0), 0);
            let jiraTotalPct = 0;
            const map = new Map();

            for (const a of rows) {
                if (a.activity_type !== 'jira') continue;
                const p = Number(a.percentage) || 0;
                jiraTotalPct += p;
                const rawName = (a.jira_issue_type || '').trim();
                let item = map.get(rawName);
                if (!item) {
                    item = {
                        name: rawName,
                        pctSum: 0,
                        entriesCount: 0,
                        ticketKeys: new Set()
                    };
                    map.set(rawName, item);
                }
                item.pctSum += p;
                item.entriesCount += 1;
                const k = (a.jira_key || '').trim();
                if (k) item.ticketKeys.add(k);
            }

            const emptyLabel = (typeof _t !== 'undefined' && _t['projects.report.jira_issue_type_empty']) || 'Not set';
            const items = Array.from(map.values()).sort((a, b) => {
                if (!a.name && b.name) return 1;
                if (a.name && !b.name) return -1;
                const diff = b.pctSum - a.pctSum;
                if (Math.abs(diff) > 0.0001) return diff;
                return a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' });
            });

            return items.map((item, idx) => ({
                name: item.name,
                label: item.name || emptyLabel,
                filterValue: item.name || '__empty__',
                days: item.pctSum / 100,
                pctOfJira: jiraTotalPct > 0 ? (item.pctSum / jiraTotalPct) * 100 : 0,
                pctOfTotal: totalPct > 0 ? (item.pctSum / totalPct) * 100 : 0,
                ticketCount: item.ticketKeys.size,
                entriesCount: item.entriesCount,
                colors: this.issueTypeColor(item.name, idx)
            }));
        },

        get jiraEpics() {
            const rows = this.filteredActivities;
            const totalPct = rows.reduce((acc, a) => acc + (Number(a.percentage) || 0), 0);
            let jiraTotalPct = 0;
            const map = new Map();

            for (const a of rows) {
                if (a.activity_type !== 'jira') continue;
                const p = Number(a.percentage) || 0;
                jiraTotalPct += p;
                const rawEpicKey = (a.jira_epic_key || '').trim();
                const rawEpicTitle = (a.jira_epic_title || '').trim();
                const bucketKey = rawEpicKey || '__empty__';

                let ep = map.get(bucketKey);
                if (!ep) {
                    ep = {
                        key: rawEpicKey,
                        title: rawEpicTitle,
                        filterValue: bucketKey,
                        isEmpty: !rawEpicKey,
                        pctSum: 0,
                        usersMap: new Map(),
                        ticketsMap: new Map()
                    };
                    map.set(bucketKey, ep);
                } else if (!ep.title && rawEpicTitle) {
                    ep.title = rawEpicTitle;
                }
                ep.pctSum += p;

                const uKey = a.user_id || a.user_name || 'unknown';
                let u = ep.usersMap.get(uKey);
                if (!u) {
                    u = {
                        userId: a.user_id || 0,
                        userName: a.user_name || '',
                        pctSum: 0,
                        entriesCount: 0
                    };
                    ep.usersMap.set(uKey, u);
                }
                u.pctSum += p;
                u.entriesCount += 1;

                const tKey = (a.jira_key || '').trim() || '—';
                let tk = ep.ticketsMap.get(tKey);
                if (!tk) {
                    tk = {
                        key: tKey,
                        title: (a.jira_title || '').trim(),
                        issueType: (a.jira_issue_type || '').trim(),
                        domainCC: (a.jira_domain_cc || '').trim(),
                        pctSum: 0,
                        usersSet: new Set(),
                        entriesCount: 0
                    };
                    ep.ticketsMap.set(tKey, tk);
                } else {
                    if (!tk.title && a.jira_title) tk.title = a.jira_title.trim();
                    if (!tk.issueType && a.jira_issue_type) tk.issueType = a.jira_issue_type.trim();
                    if (!tk.domainCC && a.jira_domain_cc) tk.domainCC = a.jira_domain_cc.trim();
                }
                tk.pctSum += p;
                tk.usersSet.add(uKey);
                tk.entriesCount += 1;
            }

            const result = [];
            for (const ep of map.values()) {
                const days = ep.pctSum / 100;
                const byUser = Array.from(ep.usersMap.values())
                    .map((u) => ({
                        userId: u.userId,
                        userName: u.userName,
                        days: u.pctSum / 100,
                        entriesCount: u.entriesCount
                    }))
                    .sort((a, b) => (b.days - a.days) || a.userName.localeCompare(b.userName));

                const children = Array.from(ep.ticketsMap.values())
                    .map((tk) => ({
                        key: tk.key,
                        title: tk.title,
                        issueType: tk.issueType,
                        domainCC: tk.domainCC,
                        days: tk.pctSum / 100,
                        pctOfEpic: ep.pctSum > 0 ? (tk.pctSum / ep.pctSum) * 100 : 0,
                        contributorsCount: tk.usersSet.size,
                        entriesCount: tk.entriesCount,
                        isDirect: !ep.isEmpty && tk.key === ep.key
                    }))
                    .sort((a, b) => (b.days - a.days) || this.compareText(a.key, b.key, 'asc'));

                result.push({
                    key: ep.key,
                    title: ep.title,
                    filterValue: ep.filterValue,
                    isEmpty: ep.isEmpty,
                    days,
                    pctOfTotal: totalPct > 0 ? (ep.pctSum / totalPct) * 100 : 0,
                    pctOfJira: jiraTotalPct > 0 ? (ep.pctSum / jiraTotalPct) * 100 : 0,
                    ticketCount: children.length,
                    contributorsCount: byUser.length,
                    byUser,
                    children
                });
            }

            const col = this.epicSortCol;
            const dir = this.epicSortDir;
            return result.sort((a, b) => {
                if (a.isEmpty && !b.isEmpty) return 1;
                if (!a.isEmpty && b.isEmpty) return -1;
                let cmp = 0;
                if (col === 'key' || col === 'title') {
                    cmp = this.compareText(a[col], b[col], dir);
                } else {
                    cmp = this.compareNum(a[col], b[col], dir);
                }
                if (cmp !== 0) return cmp;
                return (b.days - a.days) || this.compareText(a.key, b.key, 'asc');
            });
        },

        get jiraTickets() {
            const rows = this.filteredActivities;
            const totalPct = rows.reduce((acc, a) => acc + (Number(a.percentage) || 0), 0);
            let jiraTotalPct = 0;
            const map = new Map();

            for (const a of rows) {
                if (a.activity_type !== 'jira') continue;
                const p = Number(a.percentage) || 0;
                jiraTotalPct += p;
                const key = (a.jira_key || '').trim() || '—';
                let item = map.get(key);
                if (!item) {
                    item = {
                        key,
                        title: (a.jira_title || '').trim(),
                        issueType: (a.jira_issue_type || '').trim(),
                        epicKey: (a.jira_epic_key || '').trim(),
                        epicTitle: (a.jira_epic_title || '').trim(),
                        domainCC: (a.jira_domain_cc || '').trim(),
                        pctSum: 0,
                        usersMap: new Map(),
                        entries: []
                    };
                    map.set(key, item);
                } else {
                    if (!item.title && a.jira_title) {
                        item.title = a.jira_title.trim();
                    }
                    if (!item.issueType && a.jira_issue_type) {
                        item.issueType = a.jira_issue_type.trim();
                    }
                    if (!item.epicKey && a.jira_epic_key) {
                        item.epicKey = a.jira_epic_key.trim();
                    }
                    if (!item.epicTitle && a.jira_epic_title) {
                        item.epicTitle = a.jira_epic_title.trim();
                    }
                    if (!item.domainCC && a.jira_domain_cc) {
                        item.domainCC = a.jira_domain_cc.trim();
                    }
                }
                item.pctSum += p;
                item.entries.push(a);

                const uKey = a.user_id || a.user_name || 'unknown';
                let u = item.usersMap.get(uKey);
                if (!u) {
                    u = {
                        userId: a.user_id || 0,
                        userName: a.user_name || '',
                        pctSum: 0,
                        entriesCount: 0
                    };
                    item.usersMap.set(uKey, u);
                }
                u.pctSum += p;
                u.entriesCount += 1;
            }

            const result = [];
            for (const item of map.values()) {
                const days = item.pctSum / 100;
                const byUser = Array.from(item.usersMap.values())
                    .map((u) => ({
                        userId: u.userId,
                        userName: u.userName,
                        days: u.pctSum / 100,
                        entriesCount: u.entriesCount
                    }))
                    .sort((a, b) => (b.days - a.days) || a.userName.localeCompare(b.userName));

                const entries = item.entries.slice().sort((a, b) => {
                    if (a.date !== b.date) return a.date < b.date ? -1 : 1;
                    return (a.user_name || '').localeCompare(b.user_name || '');
                });

                result.push({
                    key: item.key,
                    title: item.title,
                    issueType: item.issueType,
                    epicKey: item.epicKey,
                    epicTitle: item.epicTitle,
                    domainCC: item.domainCC,
                    days,
                    pctOfTotal: totalPct > 0 ? (item.pctSum / totalPct) * 100 : 0,
                    pctOfJira: jiraTotalPct > 0 ? (item.pctSum / jiraTotalPct) * 100 : 0,
                    contributorsCount: byUser.length,
                    byUser,
                    entries
                });
            }

            const col = this.jiraSortCol;
            const dir = this.jiraSortDir;
            return result.sort((a, b) => {
                let cmp = 0;
                if (col === 'key' || col === 'title' || col === 'issueType' || col === 'epicKey' || col === 'domainCC') {
                    cmp = this.compareText(a[col], b[col], dir);
                } else {
                    cmp = this.compareNum(a[col], b[col], dir);
                }
                if (cmp !== 0) return cmp;
                return (b.days - a.days) || this.compareText(a.key, b.key, 'asc');
            });
        },

        get collaborators() {
            const rows = this.filteredActivities;
            const totalPct = rows.reduce((acc, a) => acc + (Number(a.percentage) || 0), 0);
            const map = new Map();

            for (const a of rows) {
                const uKey = a.user_id || a.user_name || 'unknown';
                let item = map.get(uKey);
                if (!item) {
                    item = {
                        userId: a.user_id || 0,
                        userName: a.user_name || '',
                        jiraPctSum: 0,
                        snPctSum: 0,
                        otherPctSum: 0,
                        totalPctSum: 0,
                        entriesCount: 0
                    };
                    map.set(uKey, item);
                }
                const p = Number(a.percentage) || 0;
                item.totalPctSum += p;
                item.entriesCount += 1;
                if (a.activity_type === 'jira') item.jiraPctSum += p;
                else if (a.activity_type === 'servicenow') item.snPctSum += p;
                else item.otherPctSum += p;
            }

            const result = [];
            for (const item of map.values()) {
                const t = item.totalPctSum;
                result.push({
                    userId: item.userId,
                    userName: item.userName,
                    jiraDays: item.jiraPctSum / 100,
                    snDays: item.snPctSum / 100,
                    otherDays: item.otherPctSum / 100,
                    totalDays: t / 100,
                    pctOfTotal: totalPct > 0 ? (t / totalPct) * 100 : 0,
                    jiraShare: t > 0 ? (item.jiraPctSum / t) * 100 : 0,
                    snShare: t > 0 ? (item.snPctSum / t) * 100 : 0,
                    otherShare: t > 0 ? (item.otherPctSum / t) * 100 : 0,
                    entriesCount: item.entriesCount
                });
            }

            const col = this.collabSortCol;
            const dir = this.collabSortDir;
            return result.sort((a, b) => {
                const cmp = col === 'userName'
                    ? this.compareText(a.userName, b.userName, dir)
                    : this.compareNum(a[col], b[col], dir);
                if (cmp !== 0) return cmp;
                return (b.totalDays - a.totalDays) || this.compareText(a.userName, b.userName, 'asc');
            });
        },

        toggleTypeFilter(type) {
            this.filterType = this.filterType === type ? '' : type;
            this.syncFiltersToURL();
        },

        toggleIssueTypeFilter(val) {
            this.filterIssueType = this.filterIssueType === val ? '' : val;
            this.syncFiltersToURL();
        },

        toggleEpicFilter(val) {
            const target = (val || '').trim();
            if (!target) return;
            this.filterEpic = this.filterEpic === target ? '' : target;
            this.syncFiltersToURL();
        },

        toggleEpicExpand(val) {
            this.expandedEpics[val] = !this.expandedEpics[val];
        },

        toggleUserFilter(userName) {
            const current = this.filterUser.trim().toLowerCase();
            if (current === (userName || '').trim().toLowerCase()) {
                this.filterUser = '';
            } else {
                this.filterUser = userName || '';
            }
            this.syncFiltersToURL();
        },

        toggleTicketExpand(key) {
            this.expandedTickets[key] = !this.expandedTickets[key];
        },

        filterOnTicket(key) {
            if (!key || key === '—') return;
            if (this.filterType === 'jira' && this.filterRef.trim().toLowerCase() === key.toLowerCase()) {
                this.filterRef = '';
                this.filterType = '';
            } else {
                this.filterType = 'jira';
                this.filterRef = key;
            }
            this.syncFiltersToURL();
        },

        openDetailForTicket(key) {
            if (key && key !== '—') {
                this.filterType = 'jira';
                this.filterRef = key;
                this.syncFiltersToURL();
            }
            this.showDetail = true;
            this.$nextTick(() => {
                const sec = document.getElementById('daily-detail-section');
                if (sec) sec.scrollIntoView({ behavior: 'smooth', block: 'start' });
            });
        },

        resetFilters() {
            this.filterUser = '';
            this.filterType = '';
            this.filterDomainCC = '';
            this.filterIssueType = '';
            this.filterEpic = '';
            this.filterRef = '';
            this.filterComment = '';
            this.syncFiltersToURL();
        },

        openJira(key) {
            if (!this.jiraBaseURL || !key || key === '—') return;
            const base = this.jiraBaseURL.replace(/\/+$/, '');
            window.open(base + '/browse/' + encodeURIComponent(key), 'jira-ticket', 'width=1000,height=800,noopener,noreferrer');
        },

        roundNum(v, decimals) {
            const factor = Math.pow(10, decimals);
            return Math.round((Number(v) || 0) * factor) / factor;
        },

        formatDays(d) {
            const unit = (typeof _t !== 'undefined' && _t['projects.report.unit_days']) || 'd';
            return this.roundNum(d, 2) + ' ' + unit;
        },

        formatPct(p) {
            return this.roundNum(p, 1) + '%';
        },

        typeLabel(type) {
            if (typeof _t !== 'undefined') {
                if (type === 'jira' && _t['projects.manual.type_jira']) return _t['projects.manual.type_jira'];
                if (type === 'servicenow' && _t['projects.manual.type_servicenow']) return _t['projects.manual.type_servicenow'];
                if (_t['projects.manual.type_other']) return _t['projects.manual.type_other'];
            }
            return type;
        },

        exportExcel() {
            if (typeof XLSX === 'undefined') {
                alert('Impossible de charger la librairie Excel. Vérifiez votre connexion.');
                return;
            }
            const t = (key, fallback) => (typeof _t !== 'undefined' && _t[key]) ? _t[key] : fallback;
            const wb = XLSX.utils.book_new();
            const sum = this.summary;

            // Sheet 1: Summary (type breakdown + collaborator breakdown)
            const sheetSummaryData = [
                [t('projects.report.activity_type', 'Type'), t('projects.report.days_col', 'Days (MD)'), t('projects.report.share_col', 'Share') + ' (%)', t('projects.report.entries_count', 'Entries')],
                [this.typeLabel('jira'), this.roundNum(sum.jira.days, 2), this.roundNum(sum.jira.pct, 1), sum.jira.entries],
                [this.typeLabel('servicenow'), this.roundNum(sum.servicenow.days, 2), this.roundNum(sum.servicenow.pct, 1), sum.servicenow.entries],
                [this.typeLabel('other'), this.roundNum(sum.other.days, 2), this.roundNum(sum.other.pct, 1), sum.other.entries],
                [t('projects.report.total', 'Total'), this.roundNum(sum.totalDays, 2), sum.totalDays > 0 ? 100 : 0, sum.totalEntries],
                [],
                [t('projects.report.user', 'User'), this.typeLabel('jira'), this.typeLabel('servicenow'), this.typeLabel('other'), t('projects.report.total', 'Total'), t('projects.report.share_col', 'Share') + ' (%)']
            ];
            for (const c of this.collaborators) {
                sheetSummaryData.push([
                    c.userName,
                    this.roundNum(c.jiraDays, 2),
                    this.roundNum(c.snDays, 2),
                    this.roundNum(c.otherDays, 2),
                    this.roundNum(c.totalDays, 2),
                    this.roundNum(c.pctOfTotal, 1)
                ]);
            }
            const wsSummary = XLSX.utils.aoa_to_sheet(sheetSummaryData);
            XLSX.utils.book_append_sheet(wb, wsSummary, t('projects.report.sheet_summary', 'Summary').slice(0, 31));

            // Sheet 2: Jira Types Breakdown
            const sheetTypesData = [
                [
                    t('projects.report.jira_issue_type', 'Jira type'),
                    t('projects.report.tickets_count', 'Tickets'),
                    t('projects.report.entries_count', 'Entries'),
                    t('projects.report.days_col', 'Days (MD)'),
                    t('projects.report.share_jira_col', '% Jira'),
                    t('projects.report.share_col', 'Share') + ' (%)'
                ]
            ];
            for (const it of this.jiraIssueTypeBreakdown) {
                sheetTypesData.push([
                    it.label,
                    it.ticketCount,
                    it.entriesCount,
                    this.roundNum(it.days, 2),
                    this.roundNum(it.pctOfJira, 1),
                    this.roundNum(it.pctOfTotal, 1)
                ]);
            }
            const wsTypes = XLSX.utils.aoa_to_sheet(sheetTypesData);
            XLSX.utils.book_append_sheet(wb, wsTypes, t('projects.report.sheet_jira_types', 'Jira Types').slice(0, 31));

            // Sheet 3: Epics Breakdown
            const sheetEpicsData = [
                [
                    t('projects.report.jira_epic_key', 'EPIC key'),
                    t('projects.report.jira_epic_title', 'EPIC title'),
                    t('projects.report.tickets_count', 'Tickets'),
                    t('projects.report.contributors', 'Contributors'),
                    t('projects.report.days_col', 'Days (MD)'),
                    t('projects.report.share_jira_col', '% Jira'),
                    t('projects.report.share_col', 'Share') + ' (%)'
                ]
            ];
            for (const ep of this.jiraEpics) {
                sheetEpicsData.push([
                    ep.isEmpty ? t('projects.report.jira_epic_empty', 'No EPIC') : ep.key,
                    ep.isEmpty ? '' : (ep.title || ''),
                    ep.ticketCount,
                    ep.contributorsCount,
                    this.roundNum(ep.days, 2),
                    this.roundNum(ep.pctOfJira, 1),
                    this.roundNum(ep.pctOfTotal, 1)
                ]);
            }
            const wsEpics = XLSX.utils.aoa_to_sheet(sheetEpicsData);
            XLSX.utils.book_append_sheet(wb, wsEpics, t('projects.report.sheet_jira_epics', 'Epics').slice(0, 31));

            // Sheet 4: Jira Tickets
            const sheetJiraData = [
                [
                    t('projects.report.jira_key', 'Ticket'),
                    t('projects.report.jira_title', 'Title'),
                    t('projects.report.jira_issue_type', 'Jira type'),
                    t('projects.report.jira_epic_key', 'EPIC key'),
                    t('projects.report.jira_epic_title', 'EPIC title'),
                    t('projects.report.domain_cc', 'Domain/CC'),
                    t('projects.report.contributors', 'Contributors'),
                    '#',
                    t('projects.report.days_col', 'Days (MD)'),
                    t('projects.report.share_col', 'Share') + ' (%)',
                    t('projects.report.share_jira_col', '% Jira')
                ]
            ];
            for (const tk of this.jiraTickets) {
                const contribList = tk.byUser.map((u) => `${u.userName} (${this.roundNum(u.days, 2)})`).join(', ');
                sheetJiraData.push([
                    tk.key,
                    tk.title,
                    tk.issueType || '',
                    tk.epicKey || '',
                    tk.epicTitle || '',
                    tk.domainCC || '',
                    contribList,
                    tk.contributorsCount,
                    this.roundNum(tk.days, 2),
                    this.roundNum(tk.pctOfTotal, 1),
                    this.roundNum(tk.pctOfJira, 1)
                ]);
            }
            const wsJira = XLSX.utils.aoa_to_sheet(sheetJiraData);
            XLSX.utils.book_append_sheet(wb, wsJira, t('projects.report.sheet_jira', 'Jira Tickets').slice(0, 31));

            // Sheet 5: Daily Detail
            const sheetDetailData = [
                [
                    t('projects.report.user', 'User'),
                    t('projects.report.date', 'Date'),
                    t('projects.report.activity_type', 'Type'),
                    t('projects.report.activity_reference', 'Reference'),
                    t('projects.report.jira_issue_type', 'Jira type'),
                    t('projects.report.jira_epic_key', 'EPIC key'),
                    t('projects.report.jira_epic_title', 'EPIC title'),
                    t('projects.report.domain_cc', 'Domain/CC'),
                    t('projects.manual.comments', 'Comments'),
                    t('projects.report.activity_percentage', '% of day'),
                    t('projects.report.days_col', 'Days (MD)')
                ]
            ];
            for (const a of this.filteredActivities) {
                let ref = '—';
                if (a.activity_type === 'jira') {
                    ref = a.jira_title ? `${a.jira_key || ''} - ${a.jira_title}` : (a.jira_key || '');
                }
                sheetDetailData.push([
                    a.user_name || '',
                    a.date || '',
                    this.typeLabel(a.activity_type),
                    ref,
                    a.activity_type === 'jira' ? (a.jira_issue_type || '') : '',
                    a.activity_type === 'jira' ? (a.jira_epic_key || '') : '',
                    a.activity_type === 'jira' ? (a.jira_epic_title || '') : '',
                    a.jira_domain_cc || '',
                    a.comment || '',
                    this.roundNum(a.percentage, 1),
                    this.roundNum((Number(a.percentage) || 0) / 100, 2)
                ]);
            }
            const wsDetail = XLSX.utils.aoa_to_sheet(sheetDetailData);
            XLSX.utils.book_append_sheet(wb, wsDetail, t('projects.report.sheet_detail', 'Detail').slice(0, 31));

            const suffix = (this.filterDateFrom && this.filterDateTo) ? `_${this.filterDateFrom}_${this.filterDateTo}` : '';
            XLSX.writeFile(wb, `team_activities_report${suffix}.xlsx`);
        }
    };
}

// ============================================================
// Projects Classic Summary Synthetic Report (Alpine.js)
// ============================================================
function projectsSummaryReportApp() {
    return {
        rawRows: [],
        monthKeys: [],
        currentMonth: '',
        today: '',

        filterUser: '',
        kpiFilter: '',
        projSortCol: 'totalToDateDays',
        projSortDir: 'desc',
        collabSortCol: 'totalToDateDays',
        collabSortDir: 'desc',
        expandedProjects: {},

        init() {
            const el = document.getElementById('projects-report-data');
            if (el) {
                try {
                    const data = JSON.parse(el.textContent || '{}');
                    this.rawRows = Array.isArray(data.rows) ? data.rows : [];
                    this.monthKeys = Array.isArray(data.monthKeys) ? data.monthKeys : [];
                    this.currentMonth = data.currentMonth || '';
                    this.today = data.today || '';
                } catch (e) {
                    console.error('Failed to parse projects report data:', e);
                }
            }
            const params = new URLSearchParams(window.location.search);
            this.filterUser = params.get('user') || '';
            window._exportProjectsSummaryReport = () => this.exportExcel();
        },

        get hasClientFilters() {
            return !!(this.filterUser.trim() || this.kpiFilter);
        },

        syncUserFilterToURL() {
            const url = new URL(window.location.href);
            const v = this.filterUser.trim();
            if (v) {
                url.searchParams.set('user', v);
            } else {
                url.searchParams.delete('user');
            }
            window.history.replaceState(null, '', url.toString());
        },

        compareText(a, b, dir) {
            const sa = (a || '').trim();
            const sb = (b || '').trim();
            if (!sa && !sb) return 0;
            if (!sa) return 1;
            if (!sb) return -1;
            return sa.localeCompare(sb, undefined, { numeric: true, sensitivity: 'base' }) * (dir === 'asc' ? 1 : -1);
        },

        compareNum(a, b, dir) {
            const diff = (Number(a) || 0) - (Number(b) || 0);
            return dir === 'asc' ? diff : -diff;
        },

        sortTable(prefix, col, textCols) {
            const colKey = prefix + 'SortCol';
            const dirKey = prefix + 'SortDir';
            if (this[colKey] === col) {
                this[dirKey] = this[dirKey] === 'asc' ? 'desc' : 'asc';
            } else {
                this[colKey] = col;
                this[dirKey] = textCols.includes(col) ? 'asc' : 'desc';
            }
        },

        sortProjBy(col) {
            this.sortTable('proj', col, ['code', 'name', 'teamName', 'endDate']);
        },

        sortCollabBy(col) {
            this.sortTable('collab', col, ['displayName']);
        },

        ariaSort(activeCol, activeDir, col) {
            if (activeCol !== col) return 'none';
            return activeDir === 'asc' ? 'ascending' : 'descending';
        },

        get userFilteredProjects() {
            const uq = this.filterUser.trim().toLowerCase();
            const out = [];
            for (const p of this.rawRows) {
                const isDelayed = !!(p.initial_end_date && p.end_date && p.end_date > p.initial_end_date);
                const isOverdue = !!(p.active && p.end_date && this.today && p.end_date < this.today);
                const hasAlert = isDelayed || isOverdue;

                let userRows = Array.isArray(p.user_rows) ? p.user_rows : [];
                let monthTotals = {};
                let periodDays = 0;
                let totalPastDays = 0;
                let totalToDateDays = 0;
                let totalDays = 0;

                if (uq) {
                    userRows = userRows.filter((u) => {
                        const raw = (u.user_name || '').toLowerCase();
                        const disp = (u.display_name || '').toLowerCase();
                        return raw.includes(uq) || disp.includes(uq);
                    });
                    if (userRows.length === 0) continue;
                    for (const mk of this.monthKeys) {
                        monthTotals[mk] = 0;
                    }
                    for (const u of userRows) {
                        const md = u.monthly_days || {};
                        for (const mk of this.monthKeys) {
                            const val = Number(md[mk]) || 0;
                            monthTotals[mk] += val;
                            periodDays += val;
                        }
                        totalPastDays += Number(u.total_past_days) || 0;
                        totalToDateDays += Number(u.total_todate_days) || 0;
                        totalDays += Number(u.total_days) || 0;
                    }
                } else {
                    const mt = p.month_totals || {};
                    for (const mk of this.monthKeys) {
                        const val = Number(mt[mk]) || 0;
                        monthTotals[mk] = val;
                        periodDays += val;
                    }
                    totalPastDays = Number(p.total_past_days) || 0;
                    totalToDateDays = Number(p.total_todate_days) || 0;
                    totalDays = Number(p.total_days) || 0;
                }

                out.push({
                    id: p.id,
                    code: p.code || '',
                    name: p.name || '',
                    teamName: p.team_name || '',
                    active: !!p.active,
                    miniProject: !!p.mini_project,
                    startDate: p.start_date || '',
                    endDate: p.end_date || '',
                    initialEndDate: p.initial_end_date || '',
                    isDelayed,
                    isOverdue,
                    hasAlert,
                    monthTotals,
                    periodDays,
                    totalPastDays,
                    totalToDateDays,
                    totalDays,
                    share: 0,
                    userRows
                });
            }
            return out;
        },

        get filteredProjects() {
            let list = this.userFilteredProjects;
            if (this.kpiFilter === 'mini') {
                list = list.filter((p) => p.miniProject);
            } else if (this.kpiFilter === 'standard') {
                list = list.filter((p) => !p.miniProject);
            } else if (this.kpiFilter === 'alerts') {
                list = list.filter((p) => p.hasAlert);
            }
            const totalToDate = list.reduce((acc, p) => acc + p.totalToDateDays, 0);
            const totalAll = list.reduce((acc, p) => acc + p.totalDays, 0);
            const denom = totalToDate > 0 ? totalToDate : totalAll;
            return list.map((p) => ({
                ...p,
                share: denom > 0 ? ((totalToDate > 0 ? p.totalToDateDays : p.totalDays) / denom) * 100 : 0
            }));
        },

        get kpi() {
            const list = this.filteredProjects;
            let activeCount = 0;
            let miniCount = 0;
            let standardCount = 0;
            let alertsCount = 0;
            let delayedCount = 0;
            let overdueCount = 0;
            let periodDays = 0;
            let pastDays = 0;
            let toDateDays = 0;
            let allDays = 0;
            let miniToDateDays = 0;
            let standardToDateDays = 0;
            const userIDs = new Set();

            for (const p of list) {
                if (p.active) activeCount += 1;
                if (p.miniProject) {
                    miniCount += 1;
                    miniToDateDays += p.totalToDateDays;
                } else {
                    standardCount += 1;
                    standardToDateDays += p.totalToDateDays;
                }
                if (p.isDelayed) delayedCount += 1;
                if (p.isOverdue) overdueCount += 1;
                if (p.hasAlert) alertsCount += 1;
                periodDays += p.periodDays;
                pastDays += p.totalPastDays;
                toDateDays += p.totalToDateDays;
                allDays += p.totalDays;
                for (const u of p.userRows) {
                    if (u.user_id) userIDs.add(u.user_id);
                    else if (u.user_name) userIDs.add(u.user_name);
                }
            }

            return {
                projectsCount: list.length,
                activeCount,
                miniCount,
                standardCount,
                alertsCount,
                delayedCount,
                overdueCount,
                activeCollaborators: userIDs.size,
                periodDays,
                pastDays,
                toDateDays,
                allDays,
                miniToDateDays,
                standardToDateDays,
                miniShare: toDateDays > 0 ? (miniToDateDays / toDateDays) * 100 : 0,
                standardShare: toDateDays > 0 ? (standardToDateDays / toDateDays) * 100 : 0
            };
        },

        get topProjectsBar() {
            const list = this.filteredProjects.slice().sort((a, b) => (b.totalToDateDays - a.totalToDateDays) || (b.totalDays - a.totalDays));
            const colors = ['bg-blue-500', 'bg-emerald-500', 'bg-amber-500', 'bg-purple-500', 'bg-indigo-500'];
            const totalToDate = list.reduce((acc, p) => acc + p.totalToDateDays, 0);
            const useAll = totalToDate <= 0;
            const denom = useAll ? list.reduce((acc, p) => acc + p.totalDays, 0) : totalToDate;
            if (denom <= 0) return [];

            const segments = [];
            let otherDays = 0;
            list.forEach((p, idx) => {
                const val = useAll ? p.totalDays : p.totalToDateDays;
                if (val <= 0) return;
                if (segments.length < 5) {
                    segments.push({
                        key: String(p.id),
                        label: p.code ? `${p.code} · ${p.name}` : p.name,
                        days: val,
                        pct: (val / denom) * 100,
                        colorClass: colors[idx % colors.length]
                    });
                } else {
                    otherDays += val;
                }
            });
            if (otherDays > 0) {
                const otherLabel = (typeof _t !== 'undefined' && _t['projects.report.other_projects']) || 'Other projects';
                segments.push({
                    key: 'other',
                    label: otherLabel,
                    days: otherDays,
                    pct: (otherDays / denom) * 100,
                    colorClass: 'bg-gray-400'
                });
            }
            return segments;
        },

        get sortedProjects() {
            const list = this.filteredProjects.slice();
            const col = this.projSortCol;
            const dir = this.projSortDir;
            const textCols = ['code', 'name', 'teamName', 'endDate'];
            return list.sort((a, b) => {
                let cmp = 0;
                if (textCols.includes(col)) {
                    cmp = this.compareText(a[col], b[col], dir);
                } else if (col.startsWith('m:')) {
                    const mk = col.slice(2);
                    cmp = this.compareNum(a.monthTotals[mk], b.monthTotals[mk], dir);
                } else {
                    cmp = this.compareNum(a[col], b[col], dir);
                }
                if (cmp !== 0) return cmp;
                return (b.totalToDateDays - a.totalToDateDays) || this.compareText(a.name, b.name, 'asc');
            });
        },

        get grandTotals() {
            const list = this.filteredProjects;
            const monthTotals = {};
            for (const mk of this.monthKeys) {
                monthTotals[mk] = 0;
            }
            let periodDays = 0;
            let totalPastDays = 0;
            let totalToDateDays = 0;
            let totalDays = 0;
            for (const p of list) {
                for (const mk of this.monthKeys) {
                    monthTotals[mk] += p.monthTotals[mk] || 0;
                }
                periodDays += p.periodDays;
                totalPastDays += p.totalPastDays;
                totalToDateDays += p.totalToDateDays;
                totalDays += p.totalDays;
            }
            return {
                monthTotals,
                periodDays,
                totalPastDays,
                totalToDateDays,
                totalDays,
                share: (totalToDateDays > 0 || totalDays > 0) ? 100 : 0
            };
        },

        get collaborators() {
            const list = this.filteredProjects;
            const map = new Map();
            let grandToDate = 0;
            let grandAll = 0;

            for (const p of list) {
                for (const u of p.userRows) {
                    const key = u.user_id || u.user_name || 'unknown';
                    let item = map.get(key);
                    if (!item) {
                        const monthlyDays = {};
                        for (const mk of this.monthKeys) monthlyDays[mk] = 0;
                        item = {
                            userId: u.user_id || 0,
                            userName: u.user_name || '',
                            displayName: u.display_name || u.user_name || '',
                            projectsCount: 0,
                            monthlyDays,
                            periodDays: 0,
                            totalPastDays: 0,
                            totalToDateDays: 0,
                            totalDays: 0,
                            share: 0
                        };
                        map.set(key, item);
                    }
                    item.projectsCount += 1;
                    const md = u.monthly_days || {};
                    for (const mk of this.monthKeys) {
                        const val = Number(md[mk]) || 0;
                        item.monthlyDays[mk] += val;
                        item.periodDays += val;
                    }
                    const past = Number(u.total_past_days) || 0;
                    const toDate = Number(u.total_todate_days) || 0;
                    const tot = Number(u.total_days) || 0;
                    item.totalPastDays += past;
                    item.totalToDateDays += toDate;
                    item.totalDays += tot;
                    grandToDate += toDate;
                    grandAll += tot;
                }
            }

            const denom = grandToDate > 0 ? grandToDate : grandAll;
            const res = Array.from(map.values()).map((c) => ({
                ...c,
                share: denom > 0 ? ((grandToDate > 0 ? c.totalToDateDays : c.totalDays) / denom) * 100 : 0
            }));

            const col = this.collabSortCol;
            const dir = this.collabSortDir;
            return res.sort((a, b) => {
                let cmp = 0;
                if (col === 'displayName') {
                    cmp = this.compareText(a.displayName, b.displayName, dir);
                } else if (col.startsWith('m:')) {
                    const mk = col.slice(2);
                    cmp = this.compareNum(a.monthlyDays[mk], b.monthlyDays[mk], dir);
                } else {
                    cmp = this.compareNum(a[col], b[col], dir);
                }
                if (cmp !== 0) return cmp;
                return (b.totalToDateDays - a.totalToDateDays) || this.compareText(a.displayName, b.displayName, 'asc');
            });
        },

        toggleKpiFilter(kind) {
            this.kpiFilter = this.kpiFilter === kind ? '' : kind;
        },

        toggleUserFilter(name) {
            const target = (name || '').trim();
            if (this.filterUser.trim().toLowerCase() === target.toLowerCase()) {
                this.filterUser = '';
            } else {
                this.filterUser = target;
            }
            this.syncUserFilterToURL();
        },

        resetClientFilters() {
            this.filterUser = '';
            this.kpiFilter = '';
            this.syncUserFilterToURL();
        },

        toggleProjectExpand(id) {
            this.expandedProjects[id] = !this.expandedProjects[id];
        },

        get isAnyProjectExpanded() {
            return this.filteredProjects.some((p) => !!this.expandedProjects[p.id]);
        },

        expandAllProjects() {
            const next = {};
            for (const p of this.filteredProjects) {
                next[p.id] = true;
            }
            this.expandedProjects = next;
        },

        collapseAllProjects() {
            this.expandedProjects = {};
        },

        roundNum(v, decimals) {
            const factor = Math.pow(10, decimals);
            return Math.round((Number(v) || 0) * factor) / factor;
        },

        fmtNum(v) {
            return String(this.roundNum(v, 2));
        },

        formatDays(d) {
            const unit = (typeof _t !== 'undefined' && _t['projects.report.unit_days']) || 'd';
            return this.roundNum(d, 2) + ' ' + unit;
        },

        formatPct(p) {
            return this.roundNum(p, 1) + '%';
        },

        exportExcel() {
            if (typeof XLSX === 'undefined') {
                alert('Impossible de charger la librairie Excel. Vérifiez votre connexion.');
                return;
            }
            const t = (key, fallback) => (typeof _t !== 'undefined' && _t[key]) ? _t[key] : fallback;
            const wb = XLSX.utils.book_new();

            // Sheet 1: Projects Summary
            const sheetProj = [
                [
                    t('projects.report.code_col', 'Code'),
                    t('projects.report.project_col', 'Project'),
                    t('admin.projects.team', 'Team'),
                    t('projects.report.filter_status', 'Status'),
                    t('admin.projects.mini_project', 'Mini project'),
                    t('projects.report.date_from', 'From'),
                    t('projects.report.date_to', 'To'),
                    t('projects.report.initial_end_prefix', 'Init.'),
                    t('projects.report.schedule_alerts', 'Schedule alerts'),
                    ...this.monthKeys,
                    t('projects.report.period_total', 'Displayed period'),
                    t('projects.report.total_past', 'Past'),
                    t('projects.report.total_todate', 'To date'),
                    t('projects.report.total_all', 'All incl. future'),
                    t('projects.report.share_col', 'Share') + ' (%)'
                ]
            ];
            for (const p of this.sortedProjects) {
                const alerts = [];
                if (p.isDelayed) alerts.push(t('projects.report.delayed_badge', 'Delayed'));
                if (p.isOverdue) alerts.push(t('projects.report.overdue_badge', 'Overdue'));
                sheetProj.push([
                    p.code,
                    p.name,
                    p.teamName,
                    p.active ? t('projects.report.active', 'Active') : t('projects.report.inactive', 'Inactive'),
                    p.miniProject ? t('admin.yes', 'Yes') : t('admin.no', 'No'),
                    p.startDate,
                    p.endDate,
                    p.initialEndDate,
                    alerts.join(', '),
                    ...this.monthKeys.map((mk) => this.roundNum(p.monthTotals[mk], 2)),
                    this.roundNum(p.periodDays, 2),
                    this.roundNum(p.totalPastDays, 2),
                    this.roundNum(p.totalToDateDays, 2),
                    this.roundNum(p.totalDays, 2),
                    this.roundNum(p.share, 1)
                ]);
            }
            const gt = this.grandTotals;
            sheetProj.push([
                '',
                t('projects.report.total', 'Total'),
                '', '', '', '', '', '', '',
                ...this.monthKeys.map((mk) => this.roundNum(gt.monthTotals[mk], 2)),
                this.roundNum(gt.periodDays, 2),
                this.roundNum(gt.totalPastDays, 2),
                this.roundNum(gt.totalToDateDays, 2),
                this.roundNum(gt.totalDays, 2),
                this.roundNum(gt.share, 1)
            ]);
            XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet(sheetProj), t('projects.report.sheet_projects_summary', 'Projects Summary').slice(0, 31));

            // Sheet 2: Collaborators Summary
            const sheetCollab = [
                [
                    t('projects.report.user', 'User'),
                    t('projects.report.projects_col', 'Projects'),
                    ...this.monthKeys,
                    t('projects.report.period_total', 'Displayed period'),
                    t('projects.report.total_past', 'Past'),
                    t('projects.report.total_todate', 'To date'),
                    t('projects.report.total_all', 'All incl. future'),
                    t('projects.report.share_col', 'Share') + ' (%)'
                ]
            ];
            for (const c of this.collaborators) {
                sheetCollab.push([
                    c.displayName,
                    c.projectsCount,
                    ...this.monthKeys.map((mk) => this.roundNum(c.monthlyDays[mk], 2)),
                    this.roundNum(c.periodDays, 2),
                    this.roundNum(c.totalPastDays, 2),
                    this.roundNum(c.totalToDateDays, 2),
                    this.roundNum(c.totalDays, 2),
                    this.roundNum(c.share, 1)
                ]);
            }
            XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet(sheetCollab), t('projects.report.sheet_collaborators', 'Collaborators').slice(0, 31));

            // Sheet 3: Monthly Detail (flat per-user rows + total row per project)
            const sheetDetail = [
                [
                    t('projects.report.user', 'User'),
                    t('projects.report.project_col', 'Project'),
                    t('projects.report.code_col', 'Code'),
                    ...this.monthKeys,
                    t('projects.report.total_past', 'Past'),
                    t('projects.report.total_todate', 'To date'),
                    t('projects.report.total_all', 'All incl. future')
                ]
            ];
            for (const p of this.sortedProjects) {
                for (const u of p.userRows) {
                    const md = u.monthly_days || {};
                    sheetDetail.push([
                        u.display_name || u.user_name || '',
                        p.name,
                        p.code,
                        ...this.monthKeys.map((mk) => this.roundNum(md[mk], 2)),
                        this.roundNum(u.total_past_days, 2),
                        this.roundNum(u.total_todate_days, 2),
                        this.roundNum(u.total_days, 2)
                    ]);
                }
                sheetDetail.push([
                    t('projects.report.total', 'Total'),
                    p.name,
                    p.code,
                    ...this.monthKeys.map((mk) => this.roundNum(p.monthTotals[mk], 2)),
                    this.roundNum(p.totalPastDays, 2),
                    this.roundNum(p.totalToDateDays, 2),
                    this.roundNum(p.totalDays, 2)
                ]);
            }
            XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet(sheetDetail), t('projects.report.sheet_monthly_detail', 'Monthly Detail').slice(0, 31));

            XLSX.writeFile(wb, 'projects_report.xlsx');
        }
    };
}



