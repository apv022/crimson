function c = crimson_list (x)
  % A numeric vector in a form that jsonencode always writes as a list.
  x = double (x(:).');
  if (numel (x) < 2)
    c = num2cell (x);
  else
    c = x;
  endif
endfunction
