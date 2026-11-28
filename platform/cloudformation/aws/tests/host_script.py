"""Print a host bootstrap script from the CloudFormation template for local tests."""

from pathlib import Path
import sys

import yaml

template = Path(__file__).resolve().parents[1] / "template.yaml"
host = yaml.safe_load(template.read_text())["Resources"]["EcsHost"]
_, scripts = host["Properties"]["UserData"]["Fn::Base64"]["Fn::Sub"]
sys.stdout.write(scripts[sys.argv[1]])
