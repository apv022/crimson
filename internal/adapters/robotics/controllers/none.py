"""No control: every actuator stays off (motors coast with open terminals)."""


class Controller:
    def __init__(self, ctx):
        if ctx.actuators:
            ctx.assume("No control: every actuator is off; motors coast with open terminals.")

    def update(self, t, obs):
        return None
