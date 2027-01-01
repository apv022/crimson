function crimson_metric (name, value, unit, description)
  % crimson_metric (NAME, VALUE [, UNIT [, DESCRIPTION]])
  % Report a named result that checks, sweeps and comparisons can use.
  if (nargin < 3), unit = ""; endif
  if (nargin < 4), description = ""; endif
  if (ischar (value))
    m = struct ("value", NaN, "text", value, "description", description);
    printf ("[crimson] %s = %s\n", name, value);
  else
    m = struct ("value", double (value(1)), "unit", unit, "description", description);
    printf ("[crimson] %s = %.10g %s\n", name, double (value(1)), unit);
  endif
  crimson_store ("metric", struct ("name", name, "metric", m));
endfunction
