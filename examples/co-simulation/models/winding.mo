model Winding "Lumped winding heated by its copper loss"
  parameter Real C(unit="J/K") = 60 "heat capacity";
  parameter Real Rth(unit="K/W") = 2 "to ambient";
  parameter Real ambient(unit="degC") = 20;
  input Real loss(unit="W", start=0);
  output Real temperature(unit="degC", start=ambient, fixed=true);
equation
  C*der(temperature) = loss - (temperature - ambient)/Rth;
end Winding;
