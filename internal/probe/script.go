package probe

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rhuss/sandcast/internal/shell"
)

// MaxOutput is the number of characters of check output the probe script
// keeps. It must be a power of two because the script builds its cut
// pattern by doubling.
const MaxOutput = 2048

// ScriptOptions selects the sections of a probe script.
type ScriptOptions struct {
	// Facts adds the os, pkgmgr, user, shells, homerc, path, links, home and
	// env sections. Without it the script only runs the checks (a partial
	// probe).
	Facts bool
	// OvermountHome is the overmount home whose resolved path the home
	// section records. Empty leaves that section out.
	OvermountHome string
}

// CheckTimeout bounds one component check. The probe script enforces it
// with a coreutils timeout(1), or with its own setsid(1) watchdog when the
// image has setsid(1) and sleep(1) but no coreutils timeout(1); the
// container deadline (runDeadline) is the backstop for images with neither.
const CheckTimeout = 120 * time.Second

// scriptHelpers defines the shared variables and functions on top of
// shell.JSONHelpers (_jsafe). _check runs one check command in a child shell
// with stdin closed, captures stdout and stderr, cuts the output to $_max
// characters and prints one check line. Each check is bounded to $_tmax
// seconds when the image allows it; exit 124 (coreutils) or 143 (SIGTERM)
// then marks the line "timeout":true.
//
// The second argument of _check is the component's binaries, separated by
// spaces, the first one primary. path is what command -v finds for the
// primary binary. bins holds, per binary, every PATH hit (paths) and the file
// it resolves to (real, "" when the image has no readlink or the target
// cannot be resolved), in the same order (T060). via holds, for each hit, the
// steps on the way from the hit to that file (links, and directories that
// ".." leaves again), because one in a mounted workspace leads wherever the
// workspace wants. dangling lists the links on
// PATH that are no hit, because their target is missing or not an executable
// file, with the path they lead to: a mounted workspace can supply it later.
// session lists the hits and such links in the directories of
// DefaultSessionPath that PATH lacks. Both are kept apart, because a program
// run in the image does not see them (spec 004 FR-018).
//
// A coreutils timeout(1) moves itself and the check into a new process
// group and signals that group, so the check runs under it, as a background
// job whose $! is the group id. busybox timeout(1) signals only the check's
// own shell, so a process the check started kept the output pipe open until
// it ended on its own. When timeout(1) is missing or is not coreutils and
// the image has setsid(1) and sleep(1), the check therefore runs in its own
// session, and a watchdog sends SIGTERM to the whole process group after
// $_tmax seconds; the watchdog reports that it fired, so the check is marked
// with exit 143 even when it traps SIGTERM and exits otherwise.
//
// On both paths, whatever is left of the check's process group once the
// check's shell has exited is killed with SIGKILL: it can no longer change
// the result, so it gets no graceful stop, and it cannot hold the output
// open. A process that moves to a process group or session of its own
// escapes this and is bounded only by the container deadline, as is any
// check in an image with neither path. A check that exits 124 or 143 by
// itself while a time limit applies is marked as a timeout as well: its
// exit status is the only channel back from the check, so the script cannot
// tell the two apart.
//
// When the image has head(1) with -c and cat(1), the output passes through
// "head -c $_max" before it reaches a shell variable, so a check that prints
// megabytes costs neither memory nor time. cat drains the rest, so the check
// is not stopped by SIGPIPE and keeps its exit status. That status leaves
// the pipeline on fd 3 of an inner command substitution, while head writes
// to fd 4, the outer one; the inner one ends only after head and cat have
// finished, so the status is appended after the whole output and split off
// at the last line break. The check itself gets neither fd 3 nor fd 4.
// Without head or cat the output is captured whole, as before. Apart from
// timeout(1), setsid(1) and sleep(1) for the time limit and head(1) and
// cat(1) for the output bound, only shell builtins are used, so the script
// runs in images without coreutils.
//
// The watchdog relies on these details. A background job of a shell
// without job control is not a process group leader, so setsid(1) runs in
// place instead of forking: the job's $! is then the id of the check's new
// session and process group, which "kill -TERM -$_cp" and "kill -KILL
// -$_cp" signal. The watchdog subshell detaches its standard streams and
// closes fds 3 and 4, so neither it nor its sleep holds a capture pipe open.
// When it fires it exits 124, a status no signal produces, and _run turns
// that into 143; a watchdog the main shell stops before its trap is set dies
// of SIGTERM with 143 and so never counts as fired. Before it signals the
// check it ignores SIGTERM, because the main shell's kill can arrive as soon
// as the check has died and must not cut the watchdog off before it reports.
// Its TERM trap stops the pending sleep when the check ends first; a
// watchdog stopped before the trap is set leaves its sleep(1) behind, with
// every stream on /dev/null, until $_tmax seconds have passed.
const scriptHelpers = shell.JSONHelpers + shell.FollowLinks + `_cut='?'
while [ ${#_cut} -lt "$_max" ]; do _cut=$_cut$_cut; done
_to=
if timeout 10 /bin/sh -c : >/dev/null 2>&1; then _to=1; fi
_sg=
if command -v setsid >/dev/null 2>&1 && command -v sleep >/dev/null 2>&1; then
	if [ -z "$_to" ] || ! timeout --version >/dev/null 2>&1; then _sg=1; fi
fi
_hd=
if [ "$(printf abc | head -c 2 2>/dev/null)" = ab ] && command -v cat >/dev/null 2>&1; then _hd=1; fi
_lk=false
if command -v readlink >/dev/null 2>&1; then _lk=true; fi
_sdirs=
_cifs=$IFS
IFS=:
set -f
for _d in $_sdef; do
	case ":$PATH:" in *":$_d:"*) ;; *) _sdirs=$_sdirs$_d: ;; esac
done
set +f
IFS=$_cifs
_run() {
	if [ -n "$_sg" ]; then
		setsid /bin/sh -c "$1" 2>&1 </dev/null 3>&- 4>&- &
		_cp=$!
		(
			sleep "$_tmax" &
			_sp=$!
			trap 'kill "$_sp" 2>/dev/null; exit 0' TERM
			wait "$_sp" || exit 0
			trap '' TERM
			kill -TERM -"$_cp" 2>/dev/null
			exit 124
		) </dev/null >/dev/null 2>&1 3>&- 4>&- &
		_wp=$!
		wait "$_cp"
		_rc=$?
		kill -KILL -"$_cp" 2>/dev/null
		kill "$_wp" 2>/dev/null
		wait "$_wp" 2>/dev/null
		[ $? -ne 124 ] || _rc=143
		return "$_rc"
	elif [ -n "$_to" ]; then
		timeout "$_tmax" /bin/sh -c "$1" 2>&1 </dev/null 3>&- 4>&- &
		_cp=$!
		wait "$_cp"
		_rc=$?
		kill -KILL -"$_cp" 2>/dev/null
		return "$_rc"
	else
		/bin/sh -c "$1" 2>&1 </dev/null 3>&- 4>&-
	fi
}
_hits() {
	_ps= _rs= _vs= _ds= _ss= _seen=$_nl
	_cifs=$IFS
	IFS=:
	set -f
	for _d in $PATH $_nl $_sdirs; do
		case $_d in "$_nl") _in=1; continue ;; '' | [!/]*) continue ;; esac
		_f=$_d/$1
		case $_seen in *"$_nl$_f$_nl"*) continue ;; esac
		_hit "$_f" || continue
		_seen=$_seen$_f$_nl
		IFS=$_cifs
		_r= _v=
		if [ "$_lk" = true ]; then
			_r=$(_follow "$_f") || _r=
			_v=$(_steps=1; _follow "$_f") || _v=
		fi
		_v=${_v%,}
		_j=\"$(_jsafe "$_f")\" _r=\"$(_jsafe "$_r")\"
		if [ -n "$_in" ]; then
			_ss="$_ss{\"path\":$_j,\"target\":$_r,\"via\":[$_v]${_dl:+,\"dangling\":true}},"
		elif [ -n "$_dl" ]; then
			_ds="$_ds{\"path\":$_j,\"target\":$_r,\"via\":[$_v]},"
		else
			_ps=$_ps$_j,
			_rs=$_rs$_r,
			_vs="$_vs[$_v],"
		fi
		IFS=:
	done
	set +f
	IFS=$_cifs
}
_check() {
	_p= _bs=
	if [ -n "$2" ]; then
		_p=$(command -v "${2%% *}" 2>/dev/null) || _p=
		_bifs=$IFS
		IFS=' '
		set -f
		for _b in $2; do
			_in=
			_hits "$_b"
			_bs="$_bs{\"name\":\"$(_jsafe "$_b")\",\"paths\":[${_ps%,}],\"real\":[${_rs%,}],\"via\":[${_vs%,}],\"dangling\":[${_ds%,}],\"session\":[${_ss%,}]},"
		done
		set +f
		IFS=$_bifs
		_bs=${_bs%,}
	fi
	if [ -n "$_hd" ]; then
		_o=$( { _st=$( { { _run "$3"; echo "$?" >&3; } | { head -c "$_max"; cat >/dev/null; } >&4; } 3>&1 ); printf '\n%s' "$_st"; } 4>&1 )
		_e=${_o##*"$_nl"}
		_o=${_o%"$_nl"*}
		while :; do
			case $_o in *"$_nl") _o=${_o%"$_nl"} ;; *) break ;; esac
		done
	else
		_o=$(_run "$3")
		_e=$?
	fi
	case $_e in '' | *[!0-9]*) _e=-1 ;; esac
	_x=false
	if [ -n "$_to$_sg" ]; then
		case $_e in 124 | 143) _x=true ;; esac
	fi
	if [ ${#_o} -gt "$_max" ]; then
		_t=${_o#$_cut}
		if [ "$_t" != "$_o" ]; then _o=${_o%"$_t"}; fi
	fi
	printf '{"type":"check","key":"%s","exit":%d,"path":"%s","bins":[%s],"out":"%s","timeout":%s}\n' \
		"$(_jsafe "$1")" "$_e" "$(_jsafe "$_p")" "$_bs" "$(_jsafe "$_o")" "$_x"
}
`

// scriptFacts prints the os, pkgmgr, user, shells, homerc, path, links, home
// and env lines. The links line says whether the image has a readlink(1),
// without which nothing tells where a link leads. The home line names the
// overmount home and the path it resolves to, which differ when the home or a
// directory above it is a link. The path line lists the directories
// of PATH in order, an empty entry as ".", the working directory it stands for. The env line lists the exported variables other than PATH, PWD, OLDPWD and _ whose
// value has at least one absolute colon-separated entry, and the names of
// SearchPaths and StartupEnv with any value, in the order
// export -p prints them. The names come from export -p (export NAME=... or
// declare -x NAME=...) and each value from the variable itself, so a value
// that spans lines is skipped and cannot fake an entry. The
// homerc line lists the files among .bashrc, .profile and .bash_profile in
// the default user's home that assign PATH without referencing $PATH, which
// would drop directories set before them (R-05). The passwd entry
// of the current uid comes from getent when available, else from
// /etc/passwd; it supplies the user name when id -un fails (an arbitrary
// uid), the home directory when HOME is unset, and the login shell.
const scriptFacts = `_os_id= _os_id_like= _os_name= _os_version=
_osr=$_sysroot/etc/os-release
[ -r "$_osr" ] || _osr=$_sysroot/usr/lib/os-release
if [ -r "$_osr" ]; then
	while IFS='=' read -r _k _v || [ -n "$_k" ]; do
		case $_v in
		\"*\") _v=${_v#\"}; _v=${_v%\"} ;;
		\'*\') _v=${_v#\'}; _v=${_v%\'} ;;
		esac
		case $_k in
		ID) _os_id=$_v ;;
		ID_LIKE) _os_id_like=$_v ;;
		NAME) _os_name=$_v ;;
		VERSION_ID) _os_version=$_v ;;
		esac
	done < "$_osr"
fi
printf '{"type":"os","id":"%s","id_like":"%s","name":"%s","version":"%s"}\n' \
	"$(_jsafe "$_os_id")" "$(_jsafe "$_os_id_like")" "$(_jsafe "$_os_name")" "$(_jsafe "$_os_version")"
_pm=none
for _x in apt-get dnf yum apk; do
	if command -v "$_x" >/dev/null 2>&1; then _pm=$_x; break; fi
done
printf '{"type":"pkgmgr","name":"%s"}\n' "$(_jsafe "$_pm")"
_uname=$(id -un 2>/dev/null) || _uname=
_uid=$(id -u 2>/dev/null) || _uid=
_gid=$(id -g 2>/dev/null) || _gid=
_gname=$(id -gn 2>/dev/null) || _gname=
case $_uid in '' | *[!0-9]*) _uid=-1 ;; esac
case $_gid in '' | *[!0-9]*) _gid=-1 ;; esac
_pwset() { _pw_name=$1 _pw_uid=$3 _pw_home=$6 _pw_shell=$7; }
_pwent() {
	_oifs=$IFS
	IFS=:
	set -f
	_pwset $1
	set +f
	IFS=$_oifs
}
_pw_name= _pw_uid= _pw_home= _pw_shell=
if [ "$_uid" != -1 ]; then
	if command -v getent >/dev/null 2>&1; then
		_line=$(getent passwd "$_uid" 2>/dev/null) || _line=
		_pwent "${_line%%"$_nl"*}"
	fi
	if [ "$_pw_uid" != "$_uid" ] && [ -r "$_sysroot/etc/passwd" ]; then
		while IFS= read -r _line || [ -n "$_line" ]; do
			_pwent "$_line"
			if [ "$_pw_uid" = "$_uid" ]; then break; fi
		done < "$_sysroot/etc/passwd"
	fi
	if [ "$_pw_uid" != "$_uid" ]; then _pw_name= _pw_home= _pw_shell=; fi
fi
[ -n "$_uname" ] || _uname=$_pw_name
_home=${HOME:-$_pw_home}
printf '{"type":"user","name":"%s","uid":%s,"gid":%s,"group":"%s","home":"%s","shell":"%s"}\n' \
	"$(_jsafe "$_uname")" "$_uid" "$_gid" "$(_jsafe "$_gname")" "$(_jsafe "$_home")" "$(_jsafe "$_pw_shell")"
_shells=
if [ -r "$_sysroot/etc/shells" ]; then
	while IFS= read -r _line || [ -n "$_line" ]; do
		case $_line in '' | '#'*) continue ;; esac
		if [ -f "$_line" ]; then _shells="$_shells\"$(_jsafe "$_line")\","; fi
	done < "$_sysroot/etc/shells"
fi
printf '{"type":"shells","list":[%s"/bin/sh"]}\n' "$_shells"
_rcs=
if [ -n "$_home" ]; then
	for _f in .bashrc .profile .bash_profile; do
		[ -r "$_sysroot$_home/$_f" ] || continue
		_hit=
		while IFS= read -r _line || [ -n "$_line" ]; do
			_line=${_line#"${_line%%[![:space:]]*}"}
			case $_line in
			'#'*) continue ;;
			export\ PATH=* | PATH=* | readonly\ PATH=* | declare\ -x\ PATH=*) ;;
			*) continue ;;
			esac
			case $_line in
			*'$PATH'* | *'${PATH}'* | *'${PATH:'*) ;;
			*) _hit=1 ;;
			esac
		done < "$_sysroot$_home/$_f"
		if [ -n "$_hit" ]; then _rcs="$_rcs\"$(_jsafe "$_f")\","; fi
	done
fi
printf '{"type":"homerc","resets_path":[%s]}\n' "${_rcs%,}"
_pdirs=
_cifs=$IFS
IFS=:
set -f
_pp=$PATH:
for _d in $_pp; do
	_pdirs="$_pdirs\"$(_jsafe "${_d:-.}")\","
done
set +f
IFS=$_cifs
printf '{"type":"path","dirs":[%s]}\n' "${_pdirs%,}"
printf '{"type":"links","resolves":%s}\n' "$_lk"
if [ -n "$_ohome" ]; then
	_r=
	if [ "$_lk" = true ]; then _r=$(_follow "$_ohome") || _r=; fi
	printf '{"type":"home","path":"%s","target":"%s"}\n' "$(_jsafe "$_ohome")" "$(_jsafe "${_r:-$_ohome}")"
fi
_evars=
while IFS= read -r _line; do
	case $_line in
	'export '*) _n=${_line#export } ;;
	'declare -x '*) _n=${_line#declare -x } ;;
	*) continue ;;
	esac
	_n=${_n%%=*}
	case $_n in '' | [0-9]* | *[!A-Za-z0-9_]*) continue ;; esac
	case $_n in PATH | PWD | OLDPWD | _) continue ;; esac
	eval "_v=\${$_n-}"
	case $_v in '' | *"$_nl"*) continue ;; esac
	_abs=
	_cifs=$IFS
	IFS=:
	set -f
	for _d in $_v; do
		case $_d in /*) _abs=1 ;; esac
	done
	set +f
	IFS=$_cifs
	case $_n in @RECORDED_ENV@) _abs=1 ;; esac
	[ -n "$_abs" ] || continue
	_evars="$_evars{\"name\":\"$_n\",\"value\":\"$(_jsafe "$_v")\"},"
done <<_SANDCAST_ENV_
$(export -p)
_SANDCAST_ENV_
printf '{"type":"env","vars":[%s]}\n' "${_evars%,}"
`

// DefaultSessionPath is the PATH an OpenShell session falls back to when the
// sandbox process has none.
var DefaultSessionPath = []string{"/usr/local/bin", "/usr/bin", "/bin"}

// StartupEnv are the variables that name a file or directory a shell reads
// its startup configuration from (BASH_ENV for every non-interactive bash,
// ENV for interactive POSIX shells, ZDOTDIR for zsh). The env fact records
// them whatever their value.
var StartupEnv = []string{"BASH_ENV", "ENV", "ZDOTDIR"}

// Script returns the POSIX sh probe script for reqs. It prints one JSON
// object per line: with opts.Facts the os, pkgmgr, user and shells lines,
// then one check line per request in the order of reqs. Every request value
// is passed to the script as a single-quoted shell word, so check commands
// may contain any character except NUL. The script always exits 0; a failing
// check only shows in its exit field.
func Script(reqs []Request, opts ScriptOptions) string {
	var b strings.Builder
	b.WriteString("# sandcast probe script\n")
	// _sysroot prefixes the files the facts sections read; tests point it
	// at a fake tree.
	b.WriteString("_sysroot=\n")
	fmt.Fprintf(&b, "_max=%d\n", MaxOutput)
	fmt.Fprintf(&b, "_tmax=%d\n", int(CheckTimeout/time.Second))
	fmt.Fprintf(&b, "_sdef=%s\n", shell.Quote(strings.Join(DefaultSessionPath, ":")))
	fmt.Fprintf(&b, "_ohome=%s\n", shell.Quote(opts.OvermountHome))
	b.WriteString(scriptHelpers)
	if opts.Facts {
		b.WriteString(strings.Replace(scriptFacts, "@RECORDED_ENV@", strings.Join(slices.Concat(searchPathNames(), StartupEnv), " | "), 1))
	}
	for _, r := range reqs {
		fmt.Fprintf(&b, "_check %s %s %s\n", shell.Quote(r.Key), shell.Quote(strings.Join(slices.Concat(r.Bins, r.Provides), " ")), shell.Quote(r.Command))
	}
	b.WriteString("exit 0\n")
	return b.String()
}
