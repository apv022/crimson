# Helper available to Julia code run by Crimson:
#   Crimson.plot(t, y; label="response", unit="V", xlabel="time", xunit="s")
#   Crimson.metric("peak", maximum(y), "V")
module Crimson

const views = Any[]
const metrics = Any[]
const images = Any[]

function esc(io::IO, s::AbstractString)
    print(io, '"')
    for c in s
        if c == '"' || c == '\\'
            print(io, '\\', c)
        elseif c == '\n'
            print(io, "\\n")
        elseif !isvalid(c)
            print(io, "?")
        elseif c < ' '
            print(io, "\\u", string(UInt32(c), base=16, pad=4))
        else
            print(io, c)
        end
    end
    print(io, '"')
end

json(io::IO, x::AbstractString) = esc(io, x)
json(io::IO, x::Symbol) = esc(io, String(x))
json(io::IO, x::Bool) = print(io, x)
json(io::IO, ::Nothing) = print(io, "null")
json(io::IO, x::Integer) = print(io, x)
json(io::IO, x::Real) = (f = Float64(x); isfinite(f) ? print(io, f) : print(io, "null"))
function json(io::IO, x::Union{AbstractVector,Tuple})
    print(io, '[')
    for (i, v) in enumerate(x)
        i > 1 && print(io, ',')
        json(io, v)
    end
    print(io, ']')
end
function json(io::IO, x::AbstractDict)
    print(io, '{')
    for (i, (k, v)) in enumerate(x)
        i > 1 && print(io, ',')
        esc(io, string(k))
        print(io, ':')
        json(io, v)
    end
    print(io, '}')
end

"""Add a curve to a chart; curves with the same title share one."""
function plot(x, y; label="y", unit="", xlabel="x", xunit="", title="Plot", style="line")
    length(x) == length(y) && length(x) > 0 || error("Crimson.plot: x has $(length(x)) points but y has $(length(y))")
    s = Dict("name" => string(label), "x" => collect(Float64, x), "y" => collect(Float64, y), "style" => string(style))
    for v in views
        if v["type"] == "plot" && v["title"] == title
            push!(v["plot"]["series"], s)
            return nothing
        end
    end
    push!(views, Dict("type" => "plot", "title" => string(title), "plot" => Dict(
        "x" => Dict("label" => string(xlabel), "unit" => string(xunit)), "y" => Dict("label" => string(label), "unit" => string(unit)), "series" => Any[s])))
    return nothing
end
plot(y; kw...) = plot(1:length(y), y; xlabel="index", kw...)

"""Report a named result that checks, sweeps and comparisons can use."""
function metric(name, value, unit="", description="")
    m = value isa AbstractString ? Dict("value" => nothing, "text" => value, "description" => description) :
        Dict("value" => Float64(value), "unit" => string(unit), "description" => string(description))
    push!(metrics, Dict("name" => string(name), "metric" => m))
    println("[crimson] ", name, " = ", value, unit == "" ? "" : " " * unit)
    return nothing
end

"""Keep a figure object that can be written as PNG (Plots, Makie and others)."""
function keep(x)
    if x !== nothing && showable(MIME("image/png"), x)
        buf = IOBuffer()
        Base.invokelatest(show, buf, MIME("image/png"), x)
        push!(images, take!(buf))
        return true
    end
    return false
end

struct Pictures <: AbstractDisplay end
Base.display(::Pictures, x) = keep(x) ? nothing : throw(MethodError(display, (x,)))

function variables()
    out = Any[]
    for n in names(Main; all=false, imported=false)
        (n in (:Main, :Base, :Core, :Crimson, :ans, :include, :eval) || !isdefined(Main, n)) && continue
        v = getglobal(Main, n)
        (v isa Module || v isa Function || v isa Type) && continue
        shape = v isa AbstractArray ? join(size(v), "×") : v isa Union{AbstractString,Tuple,AbstractDict} ? "len $(length(v))" : ""
        text = try
            sprint(show, v; context=(:limit => true, :compact => true, :displaysize => (5, 150)))
        catch
            "?"
        end
        text = length(text) > 160 ? first(text, 157) * "..." : text
        push!(out, Dict("name" => String(n), "type" => string(typeof(v)), "shape" => shape, "summary" => text))
        length(out) >= 300 && break
    end
    return out
end

function take()
    v, m, i = copy(views), copy(metrics), copy(images)
    empty!(views)
    empty!(metrics)
    empty!(images)
    return v, m, i
end

column(names...) = [Dict("name" => n) for n in names]

# The error text without the frames of this file.
function describe(err, bt)
    err isa LoadError && return describe(err.error, bt)
    text = sprint(showerror, err)
    frames = stacktrace(bt)
    stop = findfirst(f -> endswith(string(f.file), "crimson.jl"), frames)
    stop === nothing || (frames = frames[1:stop-1])
    frames = filter(f -> !startswith(string(f.file), "./") && string(f.file) != "boot.jl" && string(f.file) != "loading.jl", frames)
    for f in first(frames, 8)
        text *= "\n    in $(f.func) at $(f.file):$(f.line)"
    end
    return text
end

function line_of(err, bt, file)
    err isa LoadError && endswith(err.file, file) && return err.line
    for f in stacktrace(bt)
        endswith(string(f.file), file) && return f.line
    end
    return 0
end

# --- one script ---

function run_script(script, out)
    start = pwd()
    pushdisplay(Pictures())
    diagnostics, code = Any[], 0
    try
        keep(Base.include(Main, abspath(script)))
    catch err
        code = 1
        bt = catch_backtrace()
        err isa InterruptException && exit(130)
        text = describe(err, bt)
        println("error: ", text)
        push!(diagnostics, Dict("severity" => "error", "message" => first(split(text, "\n    in ")), "file" => script, "line" => line_of(err, bt, script)))
    end
    cd(start)
    v, m, pics = take()
    for (i, png) in enumerate(pics)
        mkpath("figures")
        write("figures/figure-$i.png", png)
        push!(v, Dict("type" => "image", "title" => "Figure $i", "file" => "figures/figure-$i.png"))
    end
    vars = Base.invokelatest(variables)
    isempty(vars) || push!(v, Dict("type" => "table", "title" => "Variables", "table" => Dict("columns" => column("name", "type", "shape", "value"),
        "rows" => [[x["name"], x["type"], x["shape"], x["summary"]] for x in vars])))
    open(io -> json(io, Dict("metrics" => m, "views" => v, "diagnostics" => diagnostics)), out, "w")
    exit(code)
end

# --- persistent session ---

function cell(scratch, number)
    reply = Dict{String,Any}()
    try
        code = read(joinpath(scratch, "cells", number * ".jl"), String)
        value = Base.include_string(Main, code, "cell $number")
        if value !== nothing && !endswith(rstrip(code), ";") && !Base.invokelatest(keep, value)
            Core.eval(Main, :(ans = $(QuoteNode(value))))
            Base.invokelatest(show, IOContext(stdout, :limit => true, :displaysize => (30, 100)), MIME("text/plain"), value)
            println()
        end
    catch err
        bt = catch_backtrace()
        inner = err isa LoadError ? err.error : err
        reply["error"] = inner isa InterruptException ? "interrupted" : describe(err, bt)
    end
    v, m, pics = take()
    isempty(m) || push!(v, Dict("type" => "table", "title" => "Metrics", "table" => Dict("columns" => column("name", "value", "unit"),
        "rows" => [[x["name"], get(x["metric"], "text", x["metric"]["value"]), get(x["metric"], "unit", "")] for x in m])))
    for (i, png) in enumerate(pics)
        push!(v, Dict("type" => "image", "title" => "Figure $i", "file" => "data:image/png;base64," * base64(png)))
    end
    reply["views"] = v
    reply["variables"] = Base.invokelatest(variables)
    return reply
end

function base64(data::Vector{UInt8})
    abc = codeunits("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/")
    out = UInt8[]
    for i in 1:3:length(data)
        n = min(3, length(data) - i + 1)
        w = UInt32(data[i]) << 16 | (n > 1 ? UInt32(data[i+1]) << 8 : 0) | (n > 2 ? UInt32(data[i+2]) : 0)
        for k in 0:3
            push!(out, k <= n ? abc[((w>>(18-6k))&63)+1] : UInt8('='))
        end
    end
    return String(out)
end

function kernel(project, scratch)
    Base.exit_on_sigint(false)
    cd(project)
    pushdisplay(Pictures())
    requests = fdio(3)
    while true
        number = ""
        try
            eof(requests) && break
            number = strip(readline(requests))
            isempty(number) && continue
            reply = try
                cell(scratch, number)
            catch err
                Dict("error" => err isa InterruptException ? "interrupted" : sprint(showerror, err))
            end
            flush(stdout)
            flush(stderr)
            open(io -> json(io, reply), joinpath(scratch, "cells", number * ".json"), "w")
            print(stdout, "\x1ecrimson-done ", number, "\n")
            flush(stdout)
        catch err
            err isa InterruptException || rethrow()
        end
    end
end

end # module

if !isempty(ARGS) && ARGS[1] == "run"
    Crimson.run_script(ARGS[2], ARGS[3])
elseif !isempty(ARGS) && ARGS[1] == "kernel"
    Crimson.kernel(ARGS[2], ARGS[3])
end
