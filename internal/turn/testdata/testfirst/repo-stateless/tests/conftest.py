import pytest
from sqlalchemy import create_engine


@pytest.fixture(scope="session")
def db():
    engine = create_engine("postgresql+psycopg://localhost/orders_test")
    yield engine
    engine.dispose()
