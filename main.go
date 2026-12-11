package main

import "os"
import "log"
import "fmt"
import "bwaaaa/bwaaaa/lexer"
import "bwaaaa/bwaaaa/parser"
import "bwaaaa/bwaaaa/interpreter"
import "path/filepath"
import "strings"
import "encoding/base64"
import "io"
import "net/http"
import "bwaaaa/bwaaaa/store"
import tarballlib "bwaaaa/bwaaaa/helpers/tarball"
import "bwaaaa/bwaaaa/derivation"
import "bwaaaa/bwaaaa/builder"
import "unicode/utf8"
import "sort"
import "strconv"
import "bwaaaa/bwaaaa/ast"
import "io/fs"

func importSearch(path string, paths []string, allowedRoots []string) (string, error) {
    if path == "" {
        return "", fmt.Errorf("importSearch: empty path given")
    }

    allowedRootsClean := []string{}
    for _, r := range allowedRoots {
        abspath, err := filepath.Abs(r)
        if err != nil {
            return "", err
        }
        allowedRootsClean = append(allowedRootsClean, abspath)
    }

    checkPath := func (path string) (string, bool) {
        resolved, err := filepath.EvalSymlinks(path)
        if err != nil {
            return "", false
        }
        resolved, err = filepath.Abs(resolved)
        if err != nil {
            return "", false
        }
        for _, r := range allowedRootsClean {
            // thanks https://stackoverflow.com/a/62529061
            rel, err := filepath.Rel(r, resolved)
            if err != nil {
                return "", false
            }
            return resolved, !strings.HasPrefix(rel, ".." + string(filepath.Separator)) && rel != ".."
        }
        return "", false
    }

    if filepath.IsAbs(path) {
        if p, ok := checkPath(path); ok {
            return p, nil
        }
    } else {
        for _, incdir := range paths {
            if p, ok := checkPath(filepath.Join(incdir, path)); ok {
                return p, nil
            }
        }
    }

    return "", fmt.Errorf("importSearch: path '%s' could not be found or is disallowed", path)
}

func main() {
    st, err := store.New("./meowstore/")
    if err != nil {
        log.Fatal(err)
    }
    content, err := os.ReadFile("meow/meow.bwaaaa")
    if err != nil {
        log.Fatal(err)
    }
    lex := lexer.New(string(content), "meow/meow.bwaaaa")
    expr, err := parser.Parse(lex)
    if err != nil {
        log.Fatal(err)
    }
    importedFiles := make(map[string]any)
    //fmt.Println(expr.Dump(0, 2))
    env := map[string]*interpreter.Thunk{
        "builtins": interpreter.NewThunkEvaluated(map[string]*interpreter.Thunk{
            "abort": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                if argStr, isString := arg.(string); isString {
                    return nil, fmt.Errorf("abort called! message: '%s'", argStr)
                } else {
                    return nil, fmt.Errorf("abort called! with unknown arg of type %T: %v", arg, arg)
                }
            })),
            "warn": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argMsgT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argRetT := argT

                    argMsgI, err := ip.Force(argMsgT)
                    if err != nil {
                        return nil, err
                    }
                    argMsg, isString := argMsgI.(string)
                    if !isString {
                        return nil, fmt.Errorf("warn called with unknown arg for msg of type %T: %v", argMsgI, argMsgI)
                    }
                    fmt.Println("warning:", argMsg)

                    return argRetT, nil
                }), nil
            })),
            "toString": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                var toStringFn func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (string, error)
                toStringFn = func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (string, error) {
                    arg, err := ip.Force(argT)
                    if err != nil {
                        return "", err
                    }
                    switch argval := arg.(type) {
                    case string:
                        return argval, nil
                    case map[string]*interpreter.Thunk:
                        fnT, ok := argval["__toString"];
                        if !ok {
                            return "", fmt.Errorf("toString called with attrset missing the __toString attribute")
                        }
                        fn, err := ip.Force(fnT)
                        if err != nil {
                            return "", err
                        }
                        callRes, err := ip.FnCall(fn, interpreter.NewThunkEvaluated(argval), callsite)
                        if err != nil {
                            return "", err
                        }
                        var callResF any
                        thunk, ok := callRes.(*interpreter.Thunk)
                        if !ok {
                            callResF = callRes
                        } else {
                            forced, err := ip.Force(thunk)
                            if err != nil {
                                return "", err
                            }
                            callResF = forced
                        }
                        if callResS, ok := callResF.(string); ok {
                            return callResS, nil
                        } else {
                            return "", fmt.Errorf("toString: __toString returned non-string %T: %v", callResF, callResF)
                        }
                    case int64:
                        return strconv.FormatInt(argval, 10), nil
                    case []*interpreter.Thunk:
                        out := ""
                        for i, t := range argval {
                            s, err := toStringFn(ip, t, callsite)
                            if err != nil {
                                return "", err
                            }
                            if i != 0 {
                                out += " "
                            }
                            out += s
                        }
                        return out, nil
                    case bool:
                        if argval {
                            return "true", nil
                        } else {
                            return "false", nil
                        }
                    case nil:
                        return "", nil
                    default:
                        return "", fmt.Errorf("toString called with unknown arg of type %T: %v", arg, arg)
                    }
                }
                return toStringFn(ip, argT, callsite)
            })),
            "stringLength": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argStr, isString := arg.(string)
                if !isString {
                    return nil, fmt.Errorf("stringLength called with unknown arg of type %T: %v", arg, arg)
                }
                return int64(utf8.RuneCountInString(argStr)), nil
            })),
            "substring": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argStartT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argLenT := argT
                    return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                        argStrT := argT

                        argStartI, err := ip.Force(argStartT)
                        if err != nil {
                            return nil, err
                        }
                        argStart, isInt := argStartI.(int64)
                        if !isInt {
                            return nil, fmt.Errorf("substring called with unknown arg for start of type %T: %v", argStartI, argStartI)
                        }

                        argLenI, err := ip.Force(argLenT)
                        if err != nil {
                            return nil, err
                        }
                        argLen, isInt := argLenI.(int64)
                        if !isInt {
                            return nil, fmt.Errorf("substring called with unknown arg for len of type %T: %v", argLenI, argLenI)
                        }

                        argStrS, err := ip.Force(argStrT)
                        if err != nil {
                            return nil, err
                        }
                        argStr, isString := argStrS.(string)
                        if !isString {
                            return nil, fmt.Errorf("substring called with unknown arg for str of type %T: %v", argStrS, argStrS)
                        }

                        // UTF-8 capable substring, except it doesn't support compound characters like 🏳️‍⚧️
                        // TODO: support them compound characters, joined emojis etc.
                        bStart := 0
                        bLen := 0
                        var i int64 = 0
                        started := false
                        for p, r := range argStr {
                            if argStart == i {
                                bStart = p
                                started = true
                            }
                            if started {
                                if i - argStart < argLen {
                                    bLen += utf8.RuneLen(r)
                                } else {
                                    break
                                }
                            }
                            i++
                        }

                        return argStr[bStart:bStart + bLen], nil
                    }), nil
                }), nil
            })),
            "genList": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argFnT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argLenT := argT

                    argFn, err := ip.Force(argFnT)
                    if err != nil {
                        return nil, err
                    }

                    argLenI, err := ip.Force(argLenT)
                    if err != nil {
                        return nil, err
                    }
                    argLen, isInt := argLenI.(int64)
                    if !isInt {
                        return nil, fmt.Errorf("genList called with unknown arg for len of type %T: %v", argLenI, argLenI)
                    }

                    items := []*interpreter.Thunk{}
                    for i := int64(0); i < argLen; i++ {
                        callRes, err := ip.FnCall(argFn, interpreter.NewThunkEvaluated(i), callsite)
                        if err != nil {
                            return nil, err
                        }
                        switch res := callRes.(type) {
                        case *interpreter.Thunk:
                            items = append(items, res)
                        default:
                            items = append(items, interpreter.NewThunkEvaluated(callRes))
                        }
                    }

                    return items, nil
                }), nil
            })),
            "length": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argList, isList := arg.([]*interpreter.Thunk)
                if !isList {
                    return nil, fmt.Errorf("length called with unknown arg of type %T: %v", arg, arg)
                }
                return int64(len(argList)), nil
            })),
            "isFunction": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                switch arg.(type) {
                case interpreter.FnDef, interpreter.FnDefAttrs:
                    return true, nil
                default:
                    return false, nil
                }
            })),
            "first": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argList, isList := arg.([]*interpreter.Thunk)
                if !isList {
                    return nil, fmt.Errorf("first called with unknown arg of type %T: %v", arg, arg)
                }
                return argList[0], nil
            })),
            "last": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argList, isList := arg.([]*interpreter.Thunk)
                if !isList {
                    return nil, fmt.Errorf("last called with unknown arg of type %T: %v", arg, arg)
                }
                return argList[len(argList)-1], nil
            })),
            "elemAt": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argListT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argIdxT := argT

                    argListI, err := ip.Force(argListT)
                    if err != nil {
                        return nil, err
                    }
                    argList, ok := argListI.([]*interpreter.Thunk)
                    if !ok {
                        return nil, fmt.Errorf("elemAt called with unknown arg for list of type %T: %v", argListI, argListI)
                    }

                    argIdxI, err := ip.Force(argIdxT)
                    if err != nil {
                        return nil, err
                    }
                    argIdx, ok := argIdxI.(int64)
                    if !ok {
                        return nil, fmt.Errorf("elemAt called with unknown arg for index of type %T: %v", argIdxI, argIdxI)
                    }

                    return argList[argIdx], nil
                }), nil
            })),
            "attrNames": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argAttrsT := argT

                argAttrsI, err := ip.Force(argAttrsT)
                if err != nil {
                    return nil, err
                }
                argAttrs, ok := argAttrsI.(map[string]*interpreter.Thunk)
                if !ok {
                    return nil, fmt.Errorf("attrNames called with unknown arg for attrs of type %T: %v", argAttrsI, argAttrsI)
                }

                sortedKeys := []string{}
                for k := range argAttrs {
                    sortedKeys = append(sortedKeys, k)
                }
                sort.Strings(sortedKeys)

                ret := []*interpreter.Thunk{}
                for _, k := range sortedKeys {
                    ret = append(ret, interpreter.NewThunkEvaluated(k))
                }

                return ret, nil
            })),
            "attrValues": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argAttrsT := argT

                argAttrsI, err := ip.Force(argAttrsT)
                if err != nil {
                    return nil, err
                }
                argAttrs, ok := argAttrsI.(map[string]*interpreter.Thunk)
                if !ok {
                    return nil, fmt.Errorf("attrValues called with unknown arg for attrs of type %T: %v", argAttrsI, argAttrsI)
                }

                sortedKeys := []string{}
                for k := range argAttrs {
                    sortedKeys = append(sortedKeys, k)
                }
                sort.Strings(sortedKeys)

                ret := []*interpreter.Thunk{}
                for _, k := range sortedKeys {
                    ret = append(ret, argAttrs[k])
                }

                return ret, nil
            })),
            "getAttr": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argKeyT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argAttrsT := argT

                    argAttrsI, err := ip.Force(argAttrsT)
                    if err != nil {
                        return nil, err
                    }
                    argAttrs, ok := argAttrsI.(map[string]*interpreter.Thunk)
                    if !ok {
                        return nil, fmt.Errorf("getAttr called with unknown arg for attrs of type %T: %v", argAttrsI, argAttrsI)
                    }

                    argKeyI, err := ip.Force(argKeyT)
                    if err != nil {
                        return nil, err
                    }
                    argKey, ok := argKeyI.(string)
                    if !ok {
                        return nil, fmt.Errorf("getAttr called with unknown arg for key of type %T: %v", argKeyI, argKeyI)
                    }

                    value, ok := argAttrs[argKey]
                    if !ok {
                        return nil, fmt.Errorf("getAttr: missing key '%s' in %v", argKey, argAttrs)
                    }

                    return value, nil
                }), nil
            })),
            "hasAttr": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argKeyT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argAttrsT := argT

                    argAttrsI, err := ip.Force(argAttrsT)
                    if err != nil {
                        return nil, err
                    }
                    argAttrs, ok := argAttrsI.(map[string]*interpreter.Thunk)
                    if !ok {
                        return nil, fmt.Errorf("hasAttr called with unknown arg for attrs of type %T: %v", argAttrsI, argAttrsI)
                    }

                    argKeyI, err := ip.Force(argKeyT)
                    if err != nil {
                        return nil, err
                    }
                    argKey, ok := argKeyI.(string)
                    if !ok {
                        return nil, fmt.Errorf("hasAttr called with unknown arg for key of type %T: %v", argKeyI, argKeyI)
                    }

                    _, ok = argAttrs[argKey]

                    return ok, nil
                }), nil
            })),
            "mapAttrs": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argFnT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argAttrsT := argT

                    argFn, err := ip.Force(argFnT)
                    if err != nil {
                        return nil, err
                    }

                    argAttrsI, err := ip.Force(argAttrsT)
                    if err != nil {
                        return nil, err
                    }
                    argAttrs, ok := argAttrsI.(map[string]*interpreter.Thunk)
                    if !ok {
                        return nil, fmt.Errorf("mapAttrs called with unknown arg of type %T: %v", argAttrsI, argAttrsI)
                    }

                    result := map[string]*interpreter.Thunk{}
                    for k, v := range argAttrs {
                        callResA, err := ip.FnCall(argFn, interpreter.NewThunkEvaluated(k), callsite)
                        if err != nil {
                            return nil, err
                        }
                        var nextFn any
                        thunk, ok := callResA.(*interpreter.Thunk)
                        if !ok {
                            nextFn = callResA
                        } else {
                            forced, err := ip.Force(thunk)
                            if err != nil {
                                return nil, err
                            }
                            nextFn = forced
                        }
                        callRes, err := ip.FnCall(nextFn, v, callsite)
                        if err != nil {
                            return nil, err
                        }
                        switch res := callRes.(type) {
                        case *interpreter.Thunk:
                            result[k] = res
                        default:
                            result[k] = interpreter.NewThunkEvaluated(callRes)
                        }
                    }

                    return result, nil
                }), nil
            })),
            "isAttrs": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                switch arg.(type) {
                case map[string]*interpreter.Thunk:
                    return true, nil
                default:
                    return false, nil
                }
            })),
            "listToAttrs": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argListI, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argList, ok := argListI.([]*interpreter.Thunk)
                if !ok {
                    return nil, fmt.Errorf("listToAttrs called with unknown arg of type %T: %v", argListI, argListI)
                }

                result := map[string]*interpreter.Thunk{}
                for _, vT := range argList {
                    vF, err := ip.Force(vT)
                    if err != nil {
                        return nil, err
                    }
                    v, ok := vF.(map[string]*interpreter.Thunk)
                    if !ok {
                        return nil, fmt.Errorf("listToAttrs encountered unknown list element of type %T: %v", vF, vF)
                    }

                    nameT, ok := v["name"]
                    if !ok {
                        return nil, fmt.Errorf("listToAttrs list element missing name attr")
                    }
                    nameF, err := ip.Force(nameT)
                    if err != nil {
                        return nil, err
                    }
                    name, ok := nameF.(string)
                    if !ok {
                        return nil, fmt.Errorf("listToAttrs wrong type for name %T: %v", nameF, nameF)
                    }

                    valueT, ok := v["value"]
                    if !ok {
                        return nil, fmt.Errorf("listToAttrs list element missing value attr")
                    }

                    if _, ok := result[name]; ok {
                        return nil, fmt.Errorf("listToAttrs duplicate key '%s'", name)
                    }

                    result[name] = valueT
                }

                return result, nil
            })),
            "foldl'": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argFnT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argAccT := argT
                    return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                        argListT := argT

                        argFn, err := ip.Force(argFnT)
                        if err != nil {
                            return nil, err
                        }

                        argAcc, err := ip.Force(argAccT)
                        if err != nil {
                            return nil, err
                        }

                        argListI, err := ip.Force(argListT)
                        if err != nil {
                            return nil, err
                        }
                        argList, ok := argListI.([]*interpreter.Thunk)
                        if !ok {
                            return nil, fmt.Errorf("foldl' called with unknown arg for list of type %T: %v", argListI, argListI)
                        }

                        for _, e := range argList {
                            callResA, err := ip.FnCall(argFn, interpreter.NewThunkEvaluated(argAcc), callsite)
                            if err != nil {
                                return nil, err
                            }
                            var nextFn any
                            thunk, ok := callResA.(*interpreter.Thunk)
                            if !ok {
                                nextFn = callResA
                            } else {
                                forced, err := ip.Force(thunk)
                                if err != nil {
                                    return nil, err
                                }
                                nextFn = forced
                            }
                            callResB, err := ip.FnCall(nextFn, e, callsite)
                            if err != nil {
                                return nil, err
                            }
                            thunk, ok = callResB.(*interpreter.Thunk)
                            if !ok {
                                argAcc = callResB
                                continue
                            }
                            callRes, err := ip.Force(thunk)
                            if err != nil {
                                return nil, err
                            }
                            argAcc = callRes
                        }

                        return argAcc, nil
                    }), nil
                }), nil
            })),
            "map": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argFnT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argListT := argT

                    argFn, err := ip.Force(argFnT)
                    if err != nil {
                        return nil, err
                    }

                    argListI, err := ip.Force(argListT)
                    if err != nil {
                        return nil, err
                    }
                    argList, ok := argListI.([]*interpreter.Thunk)
                    if !ok {
                        return nil, fmt.Errorf("map called with unknown arg for list of type %T: %v", argListI, argListI)
                    }

                    result := []*interpreter.Thunk{}
                    for _, e := range argList {
                        callRes, err := ip.FnCall(argFn, e, callsite)
                        if err != nil {
                            return nil, err
                        }
                        switch res := callRes.(type) {
                        case *interpreter.Thunk:
                            result = append(result, res)
                        default:
                            result = append(result, interpreter.NewThunkEvaluated(callRes))
                        }
                    }

                    return result, nil
                }), nil
            })),
            "filter": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argFnT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argListT := argT

                    argFn, err := ip.Force(argFnT)
                    if err != nil {
                        return nil, err
                    }

                    argListI, err := ip.Force(argListT)
                    if err != nil {
                        return nil, err
                    }
                    argList, ok := argListI.([]*interpreter.Thunk)
                    if !ok {
                        return nil, fmt.Errorf("filter called with unknown arg for list of type %T: %v", argListI, argListI)
                    }

                    result := []*interpreter.Thunk{}
                    for _, e := range argList {
                        callResA, err := ip.FnCall(argFn, e, callsite)
                        if err != nil {
                            return nil, err
                        }
                        var callResF any
                        thunk, ok := callResA.(*interpreter.Thunk)
                        if ok {
                            callResF, err = ip.Force(thunk)
                            if err != nil {
                                return nil, err
                            }
                        } else {
                            callResF = callResA
                        }

                        callRes, ok := callResF.(bool)
                        if !ok {
                            return nil, fmt.Errorf("filter called with invalid type for filter function return %T: %v", callResF, callResF)
                        }
                        if callRes {
                            result = append(result, e)
                        }
                    }

                    return result, nil
                }), nil
            })),
            "sort": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argFnT := argT
                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argListT := argT

                    argFn, err := ip.Force(argFnT)
                    if err != nil {
                        return nil, err
                    }

                    argListI, err := ip.Force(argListT)
                    if err != nil {
                        return nil, err
                    }
                    argList, ok := argListI.([]*interpreter.Thunk)
                    if !ok {
                        return nil, fmt.Errorf("sort called with unknown arg for list of type %T: %v", argListI, argListI)
                    }

                    result := []*interpreter.Thunk{}
                    result = append(result, argList...)

                    var sortError error = nil;
                    sort.Slice(result, func(i int, j int) bool {
                        if sortError != nil {
                            return false
                        }
                        callResA, err := ip.FnCall(argFn, result[i], callsite)
                        if err != nil {
                            sortError = err
                            return false
                        }
                        var nextFn any
                        thunk, ok := callResA.(*interpreter.Thunk)
                        if !ok {
                            nextFn = callResA
                        } else {
                            forced, err := ip.Force(thunk)
                            if err != nil {
                                sortError = err
                            return false
                            }
                            nextFn = forced
                        }
                        callResB, err := ip.FnCall(nextFn, result[j], callsite)
                        if err != nil {
                            sortError = err
                            return false
                        }
                        var callResF any
                        thunk, ok = callResB.(*interpreter.Thunk)
                        if ok {
                            callResF, err = ip.Force(thunk)
                            if err != nil {
                                sortError = err
                                return false
                            }
                        } else {
                            callResF = callResB
                        }

                        callRes, ok := callResF.(bool)
                        if !ok {
                            sortError = fmt.Errorf("sort called with invalid type for sort function return %T: %v", callResF, callResF)
                            return false
                        }
                        return callRes
                    })
                    if sortError != nil {
                        return nil, sortError
                    }

                    return result, nil
                }), nil
            })),
            "readDir": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argStr, ok := arg.(string)
                if !ok {
                    return nil, fmt.Errorf("readDir called with non-string argument %T: %v", arg, arg)
                }
                importPaths := []string{}
                if callsite.File != "" {
                    importPaths = append(importPaths, filepath.Dir(callsite.File))
                }
                cwd, err := os.Getwd()
                if err != nil {
                    return nil, err
                }
                importPaths = append(importPaths, cwd)
                // prepare path
                path, err := importSearch(argStr, importPaths, []string{"/"})
                if err != nil {
                    return nil, err
                }
                // read
                ret := make(map[string]*interpreter.Thunk)
                entries, err := os.ReadDir(path)
                if err != nil {
                    return nil, err
                }
                for _, entry := range entries {
                    switch mode := entry.Type(); {
                    case mode.IsRegular():
                        ret[entry.Name()] = interpreter.NewThunkEvaluated("regular")
                    case mode.IsDir():
                        ret[entry.Name()] = interpreter.NewThunkEvaluated("directory")
                    case mode & fs.ModeSymlink != 0:
                        ret[entry.Name()] = interpreter.NewThunkEvaluated("symlink")
                    default:
                        ret[entry.Name()] = interpreter.NewThunkEvaluated("unknown")
                    }
                }
                return ret, nil
            })),
            "readFile": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argStr, ok := arg.(string)
                if !ok {
                    return nil, fmt.Errorf("readFile called with non-string argument %T: %v", arg, arg)
                }
                importPaths := []string{}
                if callsite.File != "" {
                    importPaths = append(importPaths, filepath.Dir(callsite.File))
                }
                cwd, err := os.Getwd()
                if err != nil {
                    return nil, err
                }
                importPaths = append(importPaths, cwd)
                // prepare path
                path, err := importSearch(argStr, importPaths, []string{"/"})
                if err != nil {
                    return nil, err
                }
                // read
                content, err := os.ReadFile(path)
                if err != nil {
                    return nil, err
                }
                return string(content), nil
            })),
            "import": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                if argStr, isString := arg.(string); isString {
                    importPaths := []string{}
                    if callsite.File != "" {
                        importPaths = append(importPaths, filepath.Dir(callsite.File))
                    }
                    cwd, err := os.Getwd()
                    if err != nil {
                        return nil, err
                    }
                    importPaths = append(importPaths, cwd)
                    // prepare path
                    path, err := importSearch(argStr, importPaths, []string{"/"})
                    if err != nil {
                        return nil, err
                    }
                    // check if already imported
                    val, exists := importedFiles[path]
                    if exists {
                        return val, nil
                    }
                    // parse
                    content, err := os.ReadFile(path)
                    if err != nil {
                        return nil, err
                    }
                    expr, err := parser.Parse(lexer.New(string(content), path))
                    if err != nil {
                        return nil, fmt.Errorf("Parse error when importing %s: %w", path, err)
                    }
                    // eval & save to list of imported files
                    val, err = ip.EvalLazy(expr)
                    if err != nil {
                        return nil, err
                    }
                    importedFiles[path] = val
                    return val, nil
                } else {
                    return nil, fmt.Errorf("import called with non-string argument %T: %v", arg, arg)
                }
            })),
            "fetchhttp": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argAttrs, isAttrs := arg.(map[string]*interpreter.Thunk)
                if !isAttrs {
                    return nil, fmt.Errorf("fetchhttp called with unknown arg of type %T: %v", arg, arg)
                }

                // get name arg
                name := "fetchhttp"
                nameT := argAttrs["name"]
                if nameT != nil {
                    nameF, err := ip.Force(nameT)
                    if err != nil {
                        return nil, err
                    }
                    nameS, isString := nameF.(string)
                    if !isString {
                        return nil, fmt.Errorf("fetchhttp called with invalid type for name arg %T: %v", nameF, nameF)
                    }
                    name = nameS
                }

                // get url arg
                urlT := argAttrs["url"]
                if urlT == nil {
                    return nil, fmt.Errorf("fetchhttp called with missing argument url")
                }
                urlF, err := ip.Force(urlT)
                if err != nil {
                    return nil, err
                }
                url, isString := urlF.(string)
                if !isString {
                    return nil, fmt.Errorf("fetchhttp called with invalid type for url arg %T: %v", urlF, urlF)
                }

                // get hash arg
                hashT := argAttrs["hash"]
                if hashT == nil {
                    return nil, fmt.Errorf("fetchhttp called with missing argument hash")
                }
                hashF, err := ip.Force(hashT)
                if err != nil {
                    return nil, err
                }
                hash, isString := hashF.(string)
                if !isString {
                    return nil, fmt.Errorf("fetchhttp called with invalid type for hash arg %T: %v", hashF, hashF)
                }

                // get executable arg
                executable := false
                executableT := argAttrs["executable"]
                if executableT != nil {
                    executableF, err := ip.Force(executableT)
                    if err != nil {
                        return nil, err
                    }
                    executableB, isString := executableF.(bool)
                    if !isString {
                        return nil, fmt.Errorf("fetchhttp called with invalid type for executable arg %T: %v", executableF, executableF)
                    }
                    executable = executableB
                }

                // get tarball arg
                tarball := false
                tarballT := argAttrs["tarball"]
                if tarballT != nil {
                    tarballF, err := ip.Force(tarballT)
                    if err != nil {
                        return nil, err
                    }
                    tarballB, isString := tarballF.(bool)
                    if !isString {
                        return nil, fmt.Errorf("fetchhttp called with invalid type for tarball arg %T: %v", tarballF, tarballF)
                    }
                    tarball = tarballB
                }

                // some sanity checks
                if executable && tarball {
                    return nil, fmt.Errorf("fetchhttp: executable and tarball are mutually exclusive.")
                }

                // parse the hash
                if hash == "" {
                    hash = "sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
                    fmt.Println("fetchhttp: empty hash encountered. Assuming", hash)
                }
                if !strings.HasPrefix(hash, "sha256-") {
                    return nil, fmt.Errorf("fetchhttp called with unsupported hash format %s", hash)
                }
                ExpectedHashBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(hash, "sha256-"))
                if err != nil {
                    return nil, err
                }

                // check if what we expect is already in the store
                _, err = st.GetPath(name, "out", ExpectedHashBytes)
                if err == nil {
                    return derivation.New(name, []string{"out"}, derivation.OutputFixed, ExpectedHashBytes)
                }

                // HTTP request
                resp, err := http.Get(url)
                if err != nil {
                    return nil, err
                }
                defer resp.Body.Close()
                if resp.StatusCode >= 300 {
                    return nil, fmt.Errorf("unexpected HTTP status fetching URL: %s code: %d", url, resp.StatusCode)
                }

                var tmpPath string
                if !tarball {
                    // prepare a temporary file
                    tmpf, err := os.CreateTemp("", name)
                    if err != nil {
                        return nil, err
                    }
                    defer os.Remove(tmpf.Name())

                    // write to the temporary file
                    _, err = io.Copy(tmpf, resp.Body)
                    if err != nil {
                        tmpf.Close()
                        return nil, err
                    }
                    if err := tmpf.Close(); err != nil {
                        return nil, err
                    }

                    // set the correct permissions on the temporary file
                    var destPerms os.FileMode = 0444
                    if executable {
                        destPerms = 0555
                    }
                    if err := os.Chmod(tmpf.Name(), destPerms); err != nil {
                        return nil, err
                    }

                    tmpPath = tmpf.Name()
                } else {
                    // prepare a temporary directory
                    tmpd, err := os.MkdirTemp("", name)
                    if err != nil {
                        return nil, err
                    }
                    defer os.RemoveAll(tmpd)
                    if err := tarballlib.ExtractTarGz(tmpd, resp.Body); err != nil {
                        return nil, err
                    }
                    tmpPath = tmpd
                }

                // hash
                storeHash, err := store.Hash(tmpPath)
                if err != nil {
                    return nil, err
                }
                storeHashBytes := storeHash.Sum(nil)

                // verify the hash
                hashGot := "sha256-" + base64.StdEncoding.EncodeToString(storeHashBytes)
                if hashGot != hash {
                    return nil, fmt.Errorf("fetchhttp expected hash %s got: %s", hash, hashGot)
                }

                _, err = st.CopyToStore(tmpPath, name, "out", storeHashBytes)
                if err != nil {
                    return nil, err
                }

                return derivation.New(name, []string{"out"}, derivation.OutputFixed, storeHashBytes)
            })),
            "derivation": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                arg, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                argAttrs, isAttrs := arg.(map[string]*interpreter.Thunk)
                if !isAttrs {
                    return nil, fmt.Errorf("derivation called with unknown arg of type %T: %v", arg, arg)
                }

                // get name arg
                nameT := argAttrs["name"]
                if nameT == nil {
                    return nil, fmt.Errorf("derivation called with missing argument name")
                }
                nameF, err := ip.Force(nameT)
                if err != nil {
                    return nil, err
                }
                name, isString := nameF.(string)
                if !isString {
                    return nil, fmt.Errorf("derivation called with invalid type for name arg %T: %v", nameF, nameF)
                }

                // get buildPlatform arg
                buildPlatformT := argAttrs["buildPlatform"]
                if buildPlatformT == nil {
                    return nil, fmt.Errorf("derivation called with missing argument buildPlatform")
                }
                buildPlatformF, err := ip.Force(buildPlatformT)
                if err != nil {
                    return nil, err
                }
                buildPlatform, isString := buildPlatformF.(string)
                if !isString {
                    return nil, fmt.Errorf("derivation called with invalid type for buildPlatform arg %T: %v", buildPlatformF, buildPlatformF)
                }

                // get builder arg
                builderT := argAttrs["builder"]
                if builderT == nil {
                    return nil, fmt.Errorf("derivation called with missing argument builder")
                }
                builderF, err := ip.Force(builderT)
                if err != nil {
                    return nil, err
                }
                builder, isString := builderF.(string)
                if !isString {
                    return nil, fmt.Errorf("derivation called with invalid type for builder arg %T: %v", builderF, builderF)
                }

                // get args arg
                args := []string{}
                argsT := argAttrs["args"]
                if argsT != nil {
                    argsF, err := ip.Force(argsT)
                    if err != nil {
                        return nil, err
                    }
                    argsL, isThunkList := argsF.([]*interpreter.Thunk)
                    if !isThunkList {
                        return nil, fmt.Errorf("derivation called with invalid type for args arg %T: %v", argsF, argsF)
                    }
                    for _, iT := range argsL {
                        iF, err := ip.Force(iT)
                        if err != nil {
                            return nil, err
                        }
                        iS, isString := iF.(string)
                        if !isString {
                            return nil, fmt.Errorf("derivation called with invalid type for args element %T: %v", iF, iF)
                        }
                        args = append(args, iS)
                    }
                }

                // get inputs arg
                inputs := []*derivation.DerivationDependency{}
                inputsT := argAttrs["inputs"]
                if inputsT != nil {
                    inputsF, err := ip.Force(inputsT)
                    if err != nil {
                        return nil, err
                    }
                    inputsL, isThunkList := inputsF.([]*interpreter.Thunk)
                    if !isThunkList {
                        return nil, fmt.Errorf("derivation called with invalid type for inputs arg %T: %v", inputsF, inputsF)
                    }
                    for _, iT := range inputsL {
                        iF, err := ip.Force(iT)
                        if err != nil {
                            return nil, err
                        }

                        iM, ok := iF.(map[string]*interpreter.Thunk)
                        if !ok {
                            return nil, fmt.Errorf("derivation called with invalid type for inputs element %T: %v", iF, iF)
                        }

                        drvT, ok := iM["derivation"]
                        if !ok {
                            return nil, fmt.Errorf("derivation called with invalid element for inputs (missing derivation key in attrset)")
                        }
                        drvF, err := ip.Force(drvT)
                        if err != nil {
                            return nil, err
                        }
                        drv, ok := drvF.(*derivation.Derivation)
                        if !ok {
                            return nil, fmt.Errorf("derivation called with invalid type for inputs derivation %T: %v", drvF, drvF)
                        }

                        outpT, ok := iM["output"]
                        if !ok {
                            return nil, fmt.Errorf("derivation called with invalid element for inputs (missing output key in attrset)")
                        }
                        outpF, err := ip.Force(outpT)
                        if err != nil {
                            return nil, err
                        }
                        outp, ok := outpF.(string)
                        if !ok {
                            return nil, fmt.Errorf("derivation called with invalid type for inputs output %T: %v", outpF, outpF)
                        }

                        inputs = append(inputs, derivation.NewDependency(drv, outp))
                    }
                }

                // get outputs arg
                outputs := []string{}
                outputsT := argAttrs["outputs"]
                if outputsT != nil {
                    outputsF, err := ip.Force(outputsT)
                    if err != nil {
                        return nil, err
                    }
                    outputsL, isThunkList := outputsF.([]*interpreter.Thunk)
                    if !isThunkList {
                        return nil, fmt.Errorf("derivation called with invalid type for outputs arg %T: %v", outputsF, outputsF)
                    }
                    for _, iT := range outputsL {
                        iF, err := ip.Force(iT)
                        if err != nil {
                            return nil, err
                        }
                        iS, isString := iF.(string)
                        if !isString {
                            return nil, fmt.Errorf("derivation called with invalid type for outputs element %T: %v", iF, iF)
                        }
                        outputs = append(outputs, iS)
                    }
                } else {
                    outputs = append(outputs, "out")
                }

                // get env arg
                env := make(map[string]string)
                envT := argAttrs["env"]
                if envT != nil {
                    envF, err := ip.Force(envT)
                    if err != nil {
                        return nil, err
                    }
                    envA, isThunkAttrs := envF.(map[string]*interpreter.Thunk)
                    if !isThunkAttrs {
                        return nil, fmt.Errorf("derivation called with invalid type for env arg %T: %v", envF, envF)
                    }
                    for key, iT := range envA {
                        iF, err := ip.Force(iT)
                        if err != nil {
                            return nil, err
                        }
                        iS, isString := iF.(string)
                        if !isString {
                            return nil, fmt.Errorf("derivation called with invalid type for env value %T: %v", iF, iF)
                        }
                        env[key] = iS
                    }
                }

                // get buildFiles arg
                buildFiles := make(map[string]string)
                buildFilesT := argAttrs["buildFiles"]
                if buildFilesT != nil {
                    buildFilesF, err := ip.Force(buildFilesT)
                    if err != nil {
                        return nil, err
                    }
                    buildFilesA, isThunkAttrs := buildFilesF.(map[string]*interpreter.Thunk)
                    if !isThunkAttrs {
                        return nil, fmt.Errorf("derivation called with invalid type for buildFiles arg %T: %v", buildFilesF, buildFilesF)
                    }
                    for key, iT := range buildFilesA {
                        iF, err := ip.Force(iT)
                        if err != nil {
                            return nil, err
                        }
                        iS, isString := iF.(string)
                        if !isString {
                            return nil, fmt.Errorf("derivation called with invalid type for buildFiles value %T: %v", iF, iF)
                        }
                        buildFiles[key] = iS
                    }
                }

                // get outputMode arg
                outputModeT := argAttrs["outputMode"]
                if outputModeT == nil {
                    return nil, fmt.Errorf("derivation called with missing argument outputMode")
                }
                outputModeF, err := ip.Force(outputModeT)
                if err != nil {
                    return nil, err
                }
                outputModeS, isString := outputModeF.(string)
                if !isString {
                    return nil, fmt.Errorf("derivation called with invalid type for outputMode arg %T: %v", outputModeF, outputModeF)
                }
                var outputMode derivation.DerivationOutputMode
                switch outputModeS {
                case "ia":
                    outputMode = derivation.OutputInputAddressed
                case "ca":
                    outputMode = derivation.OutputContentAddressed
                case "fixed":
                    outputMode = derivation.OutputFixed
                default:
                    return nil, fmt.Errorf("derivation: invalid outputMode string %s", outputModeS)
                }

                var fixedHashSha256 []byte
                if outputMode == derivation.OutputFixed {
                    // get fixedHash arg
                    fixedHashT := argAttrs["fixedHash"]
                    if fixedHashT == nil {
                        return nil, fmt.Errorf("derivation called with missing argument fixedHash")
                    }
                    fixedHashF, err := ip.Force(fixedHashT)
                    if err != nil {
                        return nil, err
                    }
                    fixedHash, isString := fixedHashF.(string)
                    if !isString {
                        return nil, fmt.Errorf("derivation called with invalid type for fixedHash arg %T: %v", fixedHashF, fixedHashF)
                    }
                    if fixedHash == "" {
                        fixedHash = "sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
                        fmt.Println("derivation: empty hash encountered. Assuming", fixedHash)
                    }
                    if !strings.HasPrefix(fixedHash, "sha256-") {
                        return nil, fmt.Errorf("derivation called with unsupported fixedHash format %s", fixedHash)
                    }
                    fixedHashSha256, err = base64.StdEncoding.DecodeString(strings.TrimPrefix(fixedHash, "sha256-"))
                    if err != nil {
                        return nil, err
                    }
                }

                drv, err := derivation.New(name, outputs, outputMode, fixedHashSha256)
                if err != nil {
                    return nil, err
                }
                err = drv.SetBuildInfo(buildPlatform, builder, args, inputs, env, buildFiles)
                if err != nil {
                    return nil, err
                }

                return drv, nil
            })),
            "outPathPlaceholder": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argDerivationT := argT

                return interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                    argOutputNameT := argT

                    argDerivationF, err := ip.Force(argDerivationT)
                    if err != nil {
                        return nil, err
                    }
                    derivation, isDerivation := argDerivationF.(*derivation.Derivation)
                    if !isDerivation {
                        return nil, fmt.Errorf("outPathPlaceholder: called! with unknown arg of type %T: %v", argDerivationF, argDerivationF)
                    }

                    argOutputNameF, err := ip.Force(argOutputNameT)
                    if err != nil {
                        return nil, err
                    }
                    outputName, isString := argOutputNameF.(string)
                    if !isString {
                        return nil, fmt.Errorf("outPathPlaceholder: called! with unknown arg of type %T: %v", argOutputNameF, argOutputNameF)
                    }

                    hash, err := derivation.OutputPlaceholderHash(outputName)
                    if err != nil {
                        return nil, err
                    }

                    return hash, nil
                }), nil
            })),
            "selfOutPathPlaceholder": interpreter.NewThunkEvaluated(interpreter.NewFnDefExternal(func(ip *interpreter.Interpreter, argT *interpreter.Thunk, callsite *ast.LocationInfo) (any, error) {
                argOutputNameF, err := ip.Force(argT)
                if err != nil {
                    return nil, err
                }
                outputName, isString := argOutputNameF.(string)
                if !isString {
                    return nil, fmt.Errorf("selfOutPathPlaceholder: called! with unknown arg of type %T: %v", argOutputNameF, argOutputNameF)
                }

                hash, err := derivation.SelfOutputPlaceholderHash(outputName)
                if err != nil {
                    return nil, err
                }

                return hash, nil
            })),
        }),
    }
    ip := interpreter.New(env)
    val, err := ip.Eval(expr)
    if err != nil {
        log.Fatal(err)
    }
    derivation, isDerivation := val.(*derivation.Derivation)
    if !isDerivation {
        log.Fatal(fmt.Errorf("output val is not derivation %T: %v", val, val))
    }
    builder, err := builder.NewOciBuilder(st)
    if err != nil {
        log.Fatal(err)
    }
    built, err := builder.Build(derivation)
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(built)
}
