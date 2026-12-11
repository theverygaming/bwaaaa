patchShebangFile() {
    file="$1"
    search_path="$2"
    missing_behavior="$3"

    # ignore symlinks and non-regular files
    if [ ! -f "$file" ] || [ -L "$file" ]; then
        return 0
    fi

    # read the first line
    IFS="" read -r line < "$file" || true

    # check if the content is actually a shebang
    case "$line" in
        '#!'*)
            ;;
        *)
            return 0
            ;;
    esac

    # Split the shebang
    set -f # disable globs
    set -- ${line#'#!'}
    set +f

    # bullshit shebang?
    if [ $# -eq 0 ]; then
        return 0
    fi

    case "$1" in
        */env)
            # no args?
            if [ $# -lt 2 ]; then
                echo "could not patch shebang of $file due to missing env parameters (shebang was '$line')?"
                exit 1
            fi
            # is there an arg to env, e.g. -S? We can't handle that.
            case "$2" in
                -*)
                    echo "could not patch shebang of $file because it uses env with parameters. Maybe patch it yourself (shebang was '$line')?"
                    exit 1
                    ;;
            esac
            program="$2"
            shift 2
            ;;
        *)
            program=$(basename "$1" || true)
            shift
            ;;
    esac

    new_interpreter=$(PATH="$search_path" command -v "$program" || true)
    case "$new_interpreter" in
        /*)
            ;;
        *)
            echo "could not resolve shebang '$line' to a command (program '$program') (while patching $file)"
            if [ "$missing_behavior" == "disable" ]; then
                new_interpreter="PATCH_SHEBANGS_NO_INTERPRETER_FOUND"
            else
                exit 1
            fi
            ;;
    esac

    new_args=""
    if [ $# -ne 0 ]; then
        new_args=" $*"
    fi

    new_shebang="#!$new_interpreter$new_args"

    # old same as new? abort
    if [ "$line" == "$new_shebang" ]; then
        return 0
    fi

    echo "shebang found in $file: '$line' patched with: '$new_shebang'"

    tmpf=$(mktemp)
    # insert new shebang at start and strip the old one
    { printf '%s\n' "$new_shebang"; tail -n +2 "$file"; } > "$tmpf"
    # preserve executable bit
    if [ -x "$file" ]; then
        chmod +x "$tmpf"
    fi
    mv "$tmpf" "$file" 
}

patchShebangs() {
    folder="$1"
    search_path="$2"
    missing_behavior="$3"
    find "$folder" -type f | while IFS="" read -r f; do
        patchShebangFile "$f" "$search_path" "$missing_behavior"
    done
}
